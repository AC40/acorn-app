import SwiftUI

/// Settings › Connections: the calendars that the server reads by itself.
struct CalendarAccountsGroup: View {
    var open: (CalendarAccount?) -> Void
    @Environment(AcornStore.self) private var store

    var body: some View {
        let accounts = store.calendarAccounts?.accounts ?? []
        SettingsGroup(String(localized: "Calendars"), footer: String(localized: "They work day and night on the server, also while your Mac sleeps. Bots ask before they change something.")) {
            ForEach(accounts) { a in
                Button { open(a) } label: { AccessRow(item: .calendars(a.id)) }.buttonStyle(.acornRow)
                RowDivider(inset: 54)
            }
            AddRow(String(localized: "Add Calendar Account")) { open(nil) }
        }
        .animation(Motion.standard, value: accounts.map(\.id))
    }
}

/// Adds a calendar account, or changes one. The server signs in before it saves.
struct CalendarAccountSheet: View {
    var account: CalendarAccount?

    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    @State private var providerId = "icloud"
    @State private var server = ""
    @State private var user = ""
    @State private var password = ""
    @State private var name = ""
    @State private var defaultCalendar = ""
    @State private var chosen: [String] = []
    @State private var saving = false
    @State private var checking = false
    @State private var confirmsRemove = false
    @State private var error: AcornError?
    /// Why the list of services could not be read.
    @State private var loadError: AcornError?

    /// The account as it is now: its state goes on changing under the sheet.
    private var current: CalendarAccount? { account.map { a in store.calendarAccounts?.account(a.id) ?? a } }
    private var isNew: Bool { account == nil }
    private var providers: [CalendarProvider] { store.calendarAccounts?.providers ?? [] }
    private var provider: CalendarProvider? { providers.first { $0.id == (current?.provider ?? providerId) } }
    /// iCloud and Fastmail have one address for everybody, and the user signs
    /// in there with an email address.
    private var asksServer: Bool { provider?.server.isEmpty != false }

    var body: some View {
        SheetScaffold(isNew ? String(localized: "Add Calendar Account") : String(localized: "Calendar Account"), size: CGSize(width: 520, height: 600), cancelTitle: isNew ? String(localized: "Cancel") : String(localized: "Close"),
                      confirm: store.calendarAccounts == nil ? nil : SheetConfirm(saving ? String(localized: "Checking…") : isNew ? String(localized: "Add") : String(localized: "Save"), disabled: saving || !canSave, action: save)) {
            if store.calendarAccounts == nil { loading } else { form }
        }
        .onAppear(perform: fill)
        .task { if store.calendarAccounts == nil { await load() } }
        .interactiveDismissDisabled(saving)
    }

    private var loading: some View {
        VStack(alignment: .leading) {
            if let loadError { ErrorMessageView(loadError) { Task { await load() } } } else { SkeletonRows(count: 3, avatar: false) }
        }
        .padding(24).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    private var form: some View {
        Form {
            if let error { Section { ErrorMessageView(error) }.transition(.opacity) }
            if let current { state(current) } else { service }
            signIn
            if let current { calendars(current) }
            bots
            if isNew {
                Section {
                    Label("Stored encrypted on your server. Bots never see the password.", systemImage: "lock.shield")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
            } else {
                Section {
                    Button(role: .destructive) { confirmsRemove = true } label: { RowLabel(String(localized: "Remove Account…")) }.buttonStyle(.borderless).foregroundStyle(AcornColor.rust)
                        .confirmationDialog("Remove \(account?.name ?? "")?", isPresented: $confirmsRemove, titleVisibility: .visible) {
                            Button("Remove", role: .destructive, action: remove)
                        } message: { Text("Acorn deletes the sign-in. The calendars themselves stay with your provider.") }
                }
            }
        }
        .formStyle(.grouped)
        .disabled(saving)
        .onSubmit { if canSave, !saving { save() } }
    }

    private var service: some View {
        Section {
            PopUpPicker(String(localized: "Service"), selection: $providerId) { ForEach(providers) { Text($0.name).tag($0.id) } }
                .accessibilityIdentifier("calendar.service")
        } footer: {
            if providerId == "other" {
                Text("Any server that speaks CalDAV. Google does not work here: it allows no app passwords for calendars. Add the Google account to your Mac or iPhone instead.")
            }
        }
    }

    private var signIn: some View {
        Section {
            if asksServer {
                MonoField(String(localized: "Server"), text: $server, prompt: providerId == "nextcloud" ? "https://cloud.example.com" : "https://dav.example.com")
                    .autocorrectionDisabled()
                    #if os(iOS)
                    .textInputAutocapitalization(.never)
                    .keyboardType(.URL)
                    #endif
                    .accessibilityIdentifier("calendar.server")
            }
            let label = provider?.userLabel.nonEmpty ?? String(localized: "User name")
            TextField(label, text: $user, prompt: Text(asksServer ? "anna" : "anna@example.com"))
                .autocorrectionDisabled()
                .textContentType(.username)
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
                .phoneLabel(label)
                .accessibilityIdentifier("calendar.user")
            let secret = isNew ? provider?.steps.isEmpty == false ? String(localized: "App password") : String(localized: "Password") : String(localized: "New password")
            SecureField(secret, text: $password, prompt: Text(isNew ? "Paste it here" : "Leave empty to keep it"))
                .phoneLabel(secret)
                .accessibilityIdentifier("calendar.password")
        } footer: {
            if let p = provider, !p.steps.isEmpty, isNew || current?.status.state == .signIn {
                VStack(alignment: .leading, spacing: 8) {
                    Text("\(p.name) needs an app password: a second password only for Acorn. You can take it back at any time.")
                    NumberedSteps(p.steps)
                    if let link = p.passwordUrl.flatMap(URL.init(string:)) {
                        Link("Open the page for app passwords", destination: link).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.accent)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }

    private func state(_ a: CalendarAccount) -> some View {
        Section {
            HStack(spacing: Space.m) {
                IconTile(symbol: "calendar", tint: store.state(of: .calendars(a.id)).color)
                VStack(alignment: .leading, spacing: 2) {
                    Text(a.name).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
                    Text(a.statusLine).font(.acornCaption).foregroundStyle(a.status.state == .signIn ? AcornColor.rust : AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                    if let at = a.status.checkedAt {
                        Text("Last in contact \(at.formatted(.relative(presentation: .named)))").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                    }
                }
                Spacer(minLength: Space.s)
                if checking { ProgressView().controlSize(.small) } else {
                    Button("Check") { check(a) }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Check the account now")
                }
            }
        }
    }

    private func calendars(_ a: CalendarAccount) -> some View {
        Section {
            TextField("Name", text: $name, prompt: Text(a.name)).phoneLabel(String(localized: "Name"))
            if !a.writable.isEmpty {
                PopUpPicker(String(localized: "New events go to"), selection: $defaultCalendar) { ForEach(a.writable) { Text($0.name).tag($0.id) } }
            }
        } footer: {
            Text("Calendars: \(a.calendars.map { $0.readOnly == true ? String(localized: "\($0.name) (read-only)") : $0.name }.joined(separator: ", ")).")
        }
    }

    private var bots: some View {
        Section {
            BotAccessPicker(botIds: Binding(get: { chosen }, set: { chosen = $0 ?? [] }), canBeForAll: false)
        } header: { Text("Bots that may use it") } footer: {
            Text(chosen.isEmpty ? "No bot reads these calendars until you choose one. Calls in them show up in Meetings."
                 : "They can read its events, and add, change or delete them after you allowed it.")
        }
    }

    // MARK: Work

    private func load() async {
        loadError = nil
        do { try await store.loadCalendars() } catch {
            if !Task.isCancelled { loadError = AcornError.from(error) }
        }
    }

    private func fill() {
        guard let a = account, user.isEmpty else { return }
        (server, user, name, defaultCalendar, chosen) = (a.server, a.user, a.name, a.defaultCalendar, a.botIds)
    }

    /// Only what the user changed: a new sign-in is tried before it is saved.
    private var input: CalendarAccountInput {
        let bots = store.bots.map(\.id).filter(chosen.contains)
        guard let a = current else {
            return CalendarAccountInput(provider: providerId, server: asksServer ? server.trimmed : nil, user: user.trimmed, password: password.trimmed, botIds: bots)
        }
        var i = CalendarAccountInput()
        if asksServer, server.trimmed != a.server { i.server = server.trimmed }
        if user.trimmed != a.user { i.user = user.trimmed }
        if !password.trimmed.isEmpty { i.password = password.trimmed }
        if !name.trimmed.isEmpty, name.trimmed != a.name { i.name = name.trimmed }
        if Set(chosen) != Set(a.botIds) { i.botIds = bots }
        if defaultCalendar != a.defaultCalendar { i.defaultCalendar = defaultCalendar }
        return i
    }

    private var canSave: Bool {
        guard !user.trimmed.isEmpty, !asksServer || !server.trimmed.isEmpty else { return false }
        return isNew ? !password.trimmed.isEmpty : input != CalendarAccountInput()
    }

    private func save() {
        run {
            if let account { try await store.updateCalendarAccount(account.id, input) } else { try await store.addCalendarAccount(input) }
            dismiss()
        }
    }

    private func remove() {
        guard let account else { return }
        run { try await store.deleteCalendarAccount(account.id); dismiss() }
    }

    private func run(_ work: @escaping () async throws -> Void) {
        guard !saving else { return }
        saving = true
        withAnimation(Motion.quick) { error = nil }
        Task {
            do { try await work(); Haptics.success() } catch {
                withAnimation(Motion.quick) { self.error = AcornError.from(error) }
                Haptics.error()
            }
            saving = false
        }
    }

    private func check(_ a: CalendarAccount) {
        checking = true
        Task {
            do { try await store.checkCalendarAccount(a.id); error = nil } catch {
                withAnimation(Motion.quick) { self.error = AcornError.from(error) }
            }
            checking = false
        }
    }
}
