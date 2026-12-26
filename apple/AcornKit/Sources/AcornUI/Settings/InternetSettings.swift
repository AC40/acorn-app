import AcornKit
import SwiftUI

// "Use the internet" has three answers: everything, only some websites, or
// nothing. The choice stands on the Access page of a bot, the list below it.

enum InternetWords {
    static func title(_ p: BotPermissions) -> String {
        switch p.internet ?? .before {
        case .all: String(localized: "All websites")
        case .sites: String(localized: "Only these sites")
        case .off: String(localized: "Off")
        case .before: p.network ? String(localized: "All websites") : String(localized: "Web tools off")
        }
    }

    /// The line under the name of the ability.
    static func detail(_ p: BotPermissions, _ state: BotInternetState?) -> String {
        switch p.internet ?? .before {
        case .before where !p.network && p.shell: return String(localized: "Its web tools are off, but its commands still reach the internet. Choose “Off” to close that too.")
        case .all, .before: return BotAbility.network.detail
        case .sites, .off:
            if state?.commands == false { return String(localized: "This holds for its web tools only. Commands still reach the internet. \(state?.why ?? "")").trimmed }
            return p.internet == .off ? String(localized: "No website, also not with commands. Only what its brain needs stays open.") : String(localized: "The websites below, also with commands. It asks you for more.")
        }
    }

    /// What a plain switch cannot say. nil: the switch says it all.
    static func note(_ p: BotPermissions) -> String? {
        guard p.internet == .sites else { return nil }
        switch p.sites?.count ?? 0 {
        case 0: return String(localized: "Only websites you allow")
        case 1: return String(localized: "Only 1 website")
        case let n: return String(localized: "Only \(n) websites")
        }
    }

    static func footer(_ bot: Bot, _ state: BotInternetState?) -> String {
        var parts = [String(localized: "A website counts with all its subdomains.")]
        if let state {
            if !state.brain.isEmpty { parts.append(String(localized: "Always open, because the brain of \(bot.name) needs them: \(state.brain.joined(separator: ", ")).")) }
            if !state.brainKnown { parts.append(String(localized: "Acorn does not know which websites the brain of \(bot.name) needs. Add them here, or \(bot.name) cannot answer.")) }
        }
        return parts.joined(separator: " ")
    }
}

extension AcornStore {
    /// A bot may use a thing, but not all of it.
    func accessNote(_ item: AccessItem, _ bot: Bot) -> String? {
        item == .ability(.network) ? InternetWords.note(bot.permissions) : nil
    }
}

/// The three answers for one bot. Shows the wish at once and takes it back
/// when the server refuses.
struct InternetPicker: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @State private var wish: InternetAccess?

    var body: some View {
        let p = wish.map { bot.permissions.with(internet: $0) } ?? bot.permissions
        // A bot from before with everything on is as good as "all".
        let access = p.internet ?? .before
        let chosen = access == .before && p.network ? InternetAccess.all : access
        PopUpPicker(String(localized: "Use the internet"), selection: Binding(get: { chosen }, set: { if $0 != chosen { set($0) } })) {
            Text("All websites").tag(InternetAccess.all)
            Text("Only these sites").tag(InternetAccess.sites)
            Text("Off").tag(InternetAccess.off)
            // Not chosen yet, and commands are off: nothing in the list fits.
            if chosen == .before { Text(InternetWords.title(p)).tag(InternetAccess.before) }
        }
        .accessibilityIdentifier("access.internet.\(bot.handle)")
    }

    private func set(_ choice: InternetAccess) {
        wish = choice
        Task {
            do { try await store.setInternet(choice, bot: bot.id) } catch { store.report(error); Haptics.error() }
            if wish == choice { wish = nil }
        }
    }
}

/// The websites of a bot that has a list.
struct BotSitesGroup: View {
    var bot: Bot
    var state: BotInternetState?
    @Environment(AcornStore.self) private var store
    @State private var adding = false
    @State private var unfolded = false

    private static let first = 8

    var body: some View {
        let sites = (bot.permissions.sites ?? []).sorted()
        let folds = sites.count > Self.first + 2
        let shown = folds && !unfolded ? Array(sites.prefix(Self.first)) : sites
        SettingsGroup(String(localized: "Websites"), footer: InternetWords.footer(bot, state)) {
            if sites.isEmpty {
                Text("No website yet. Add one, or say yes when \(bot.name) asks for one.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                    .groupRow(vertical: Space.s + 4)
            }
            ForEach(Array(shown.enumerated()), id: \.element) { i, site in
                if i > 0 { RowDivider() }
                SettingsRow(title: site) {
                    Button { remove(site) } label: { Image(systemName: "xmark") }
                        .buttonStyle(.acornIcon(size: 26))
                        .help("Remove \(site)")
                        .accessibilityLabel("Remove \(site)")
                }
                .contextMenu { Button("Remove", systemImage: "trash", role: .destructive) { remove(site) } }
            }
            if folds {
                RowDivider()
                FoldRow(title: unfolded ? String(localized: "Show Fewer") : String(localized: "Show \(sites.count - Self.first) More"), inset: Space.m) {
                    Motion.toggle(opening: !unfolded) { unfolded.toggle() }
                }
            }
            RowDivider(inset: 0)
            AddRow(String(localized: "Add Websites")) { adding = true }
                .accessibilityIdentifier("access.sites.add")
        }
        .sheet(isPresented: $adding) { AddSitesSheet(bot: bot) }
    }

    private func remove(_ site: String) {
        Task { do { try await store.setInternet(removing: site, bot: bot.id) } catch { store.report(error); Haptics.error() } }
    }
}

struct AddSitesSheet: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var text = ""
    @State private var saving = false
    @State private var error: AcornError?

    /// "github.com, https://docs.python.org/3/" → two. The server checks them.
    static func sites(_ text: String) -> [String] {
        text.split { $0 == "," || $0 == ";" || $0.isWhitespace }.map(String.init)
    }

    var body: some View {
        SheetScaffold(String(localized: "Add Websites"), size: CGSize(width: 460, height: 360),
                      confirm: SheetConfirm(String(localized: "Add"), disabled: Self.sites(text).isEmpty || saving, action: save)) {
            Form {
                Section {
                    TextField("Websites", text: $text, prompt: Text("example.com, docs.python.org"), axis: .vertical)
                        .lineLimit(2...6)
                        .accessibilityIdentifier("access.sites.text")
                } footer: { Text("Several at once with commas or spaces between. \(bot.name) can open these and all their subdomains.") }
                if let error { Section { ErrorMessageView(error) } }
            }
            .formStyle(.grouped)
            .autocorrectionDisabled()
            #if os(iOS)
            .textInputAutocapitalization(.never)
            .keyboardType(.URL)
            #endif
        }
    }

    private func save() {
        saving = true
        error = nil
        Task {
            defer { saving = false }
            do { try await store.setInternet(adding: Self.sites(text), bot: bot.id); Haptics.success(); dismiss() } catch { self.error = AcornError.from(error) }
        }
    }
}
