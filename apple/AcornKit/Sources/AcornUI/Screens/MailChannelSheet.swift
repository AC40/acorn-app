import SwiftUI

/// Add or edit an email channel on a mail account from Settings › Connections.
struct MailChannelSheet: View {
    var channel: Channel?
    /// Opens the form for the API of Zoho instead.
    var useZoho: () -> Void
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss

    @State private var botId = ""
    @State private var accountId = ""
    @State private var wholeFolder = false
    @State private var botAddresses = ""
    @State private var watchFolder = "Inbox"
    @State private var allowedSenders = ""
    @State private var move = false
    @State private var folder = "Acorn"
    @State private var saving = false
    @State private var error: AcornError?
    /// Why the mail accounts could not be read.
    @State private var loadError: AcornError?

    private var isNew: Bool { channel == nil }
    private var accounts: [MailAccount] { store.mail?.accounts ?? [] }
    private var account: MailAccount? { accounts.first { $0.id == accountId } }

    private var canSave: Bool {
        guard !saving, !botId.isEmpty, account != nil else { return false }
        return wholeFolder ? !watchFolder.trimmed.isEmpty : !EmailSetupSheet.list(botAddresses).isEmpty
    }

    /// "anna+bot@example.com": most mail services deliver it to anna@example.com.
    static func suggestion(for address: String) -> String {
        guard let at = address.lastIndex(of: "@") else { return "bot@example.com" }
        return address[..<at] + "+bot" + address[at...]
    }

    var body: some View {
        SheetScaffold(isNew ? String(localized: "Add Email") : String(localized: "Edit Email"), size: CGSize(width: 560, height: 640),
                      confirm: accounts.isEmpty ? nil : SheetConfirm(isNew ? String(localized: "Connect") : String(localized: "Save"), disabled: !canSave, action: save)) {
            if store.mail == nil {
                VStack(alignment: .leading, spacing: Space.l) {
                    if let loadError {
                        ErrorMessageView(loadError) { Task { await loadAccounts() } }
                        if isNew { zohoButton }
                    } else {
                        SkeletonRows(count: 3, avatar: false)
                    }
                }
                .padding(24).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            } else if accounts.isEmpty {
                EmptyStateView(symbol: "envelope", title: String(localized: "No mail account yet"),
                               message: String(localized: "First add your mailbox in Connections. Then a bot can get mail through it.")) {
                    VStack(spacing: Space.s) {
                        Button("Add Mail Account…") { dismiss(); app.addMailAccount() }.buttonStyle(.acornPrimary(small: true))
                        zohoButton
                    }
                }
            } else {
                form
            }
        }
        .onAppear(perform: fill)
        .task { if store.mail == nil { await loadAccounts() } }
        // The accounts can come after the sheet.
        .onChange(of: accounts.first?.id, initial: true) { _, first in
            if isNew, accountId.isEmpty, let first { accountId = first }
        }
    }

    private var zohoButton: some View {
        Button("Use Zoho Mail Without IMAP…", action: useZoho).buttonStyle(.acornSecondary(small: true))
    }

    private var form: some View {
        Form {
            Section {
                PopUpPicker(String(localized: "Bot"), selection: $botId) { ForEach(store.bots) { Text($0.name).tag($0.id) } }
                PopUpPicker(String(localized: "Mail account"), selection: $accountId) {
                    if account == nil { Text("Choose…").tag(accountId) }
                    ForEach(accounts) { Text($0.title).tag($0.id) }
                }
                .accessibilityIdentifier("mailChannel.account")
            } footer: {
                Text("The bot sees only the mail that this channel brings. To let it search the whole mailbox, choose it in Connections.")
            }
            Section {
                SegmentedChoice(String(localized: "What goes to the bot"), selection: $wholeFolder, options: [false, true]) { $0 ? String(localized: "A whole folder") : String(localized: "Mail to an address") }
                if !wholeFolder {
                    FormTextArea(String(localized: "Bot addresses"), text: $botAddresses, prompt: Self.suggestion(for: account?.address ?? ""), lines: 1...3)
                }
                TextField(wholeFolder ? "Folder" : "In the folder", text: $watchFolder, prompt: Text("Inbox")).autocorrectionDisabled()
            } header: {
                Text("What goes to the bot")
            } footer: {
                Text(wholeFolder
                     ? "Every new mail in this folder goes to the bot. A rule at your mail service can sort mail into it."
                     : "An alias of this mailbox, or your address with +bot in it. Most mail services deliver both to you. Other mail is never touched, and mail that is already there stays where it is.")
            }
            Section {
                FormTextArea(String(localized: "Only from"), text: $allowedSenders, prompt: String(localized: "Empty: only you"), lines: 1...3)
            } footer: {
                Text("Empty means only your own addresses in Connections. Add others like anna@example.com or *@example.com. A single * lets everybody write to the bot. Mail with a forged sender is never delivered. Answers always ask for your approval.")
            }
            Section {
                Toggle("Move bot mail to a folder", isOn: $move).tint(AcornColor.moss)
                if move { TextField("Folder", text: $folder, prompt: Text("Acorn")).autocorrectionDisabled() }
            }
            if let error { Section { ErrorMessageView(error) } }
            if isNew { Section { zohoButton } }
        }
        .formStyle(.grouped)
        .disabled(saving)
    }

    private func loadAccounts() async {
        loadError = nil
        do { try await store.refreshMail() } catch {
            if !Task.isCancelled { loadError = AcornError.from(error) }
        }
    }

    private func fill() {
        if let c = channel, let e = c.email {
            botId = c.botId
            accountId = e.mailAccountId ?? ""
            wholeFolder = e.matchAll
            botAddresses = e.botAddresses.joined(separator: ", ")
            watchFolder = e.watchFolder
            allowedSenders = e.allowedSenders.joined(separator: ", ")
            move = e.move
            folder = e.folder
        } else if botId.isEmpty {
            botId = store.bots.first?.id ?? ""
        }
    }

    private func save() {
        saving = true
        var input = EmailInput(provider: EmailInput.account, botAddresses: EmailSetupSheet.list(botAddresses), matchAll: wholeFolder,
                               watchFolder: watchFolder.trimmed, folder: folder.trimmed, move: move, allowedSenders: EmailSetupSheet.list(allowedSenders))
        input.mailAccountId = accountId
        Task {
            do {
                try await store.saveChannel(id: channel?.id, ChannelInput(kind: isNew ? .email : nil, botId: botId, email: input))
                Haptics.success()
                dismiss()
            } catch { self.error = AcornError.from(error) }
            saving = false
        }
    }
}
