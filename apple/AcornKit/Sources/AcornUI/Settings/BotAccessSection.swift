import SwiftUI

/// Bot Settings › Access: all that this bot may use, on one page.
struct BotAccessSection: View {
    var bot: Bot
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var request: AppleKindRequest?
    @State private var query = ""
    @State private var unfolded: Set<AccessGroup> = []
    @State private var internet: BotInternetState?

    var body: some View {
        let filter = AccessFilter(query: query)
        let many = AccessGroup.allCases.reduce(0) { $0 + items($1).count } > 24
        VStack(alignment: .leading, spacing: 22) {
            #if os(macOS)
            if many { SearchField(String(localized: "Find a service or a secret"), text: $query) }
            #endif
            ForEach(AccessGroup.allCases) { group in
                let part = AccessPart(group, all: items(group).filter { filter.matches($0, store) }, open: unfolded.contains(group))
                let items = part?.items ?? []
                if !items.isEmpty || group == .services && !filter.isOn {
                    SettingsGroup(group.title, footer: footer(group)) {
                        if group == .secrets, !filter.isOn { allSecrets }
                        ForEach(Array(items.enumerated()), id: \.element) { i, item in
                            if i > 0 || group == .secrets && !filter.isOn { RowDivider(inset: 52) }
                            row(item)
                        }
                        if let part, part.folds {
                            RowDivider(inset: 52)
                            let n = part.rest.count { store.allows($0, bot) }
                            FoldRow(title: part.foldTitle, note: part.rest.isEmpty ? nil : String(localized: "\(n) on"), inset: 52) {
                                Motion.toggle(opening: !unfolded.contains(group)) { unfolded.formSymmetricDifference([group]) }
                            }
                        }
                        if group == .services, !filter.isOn {
                            if !items.isEmpty { RowDivider(inset: 0) }
                            AddRow(String(localized: "Add a Connection")) {
                                app.botSettings = nil
                                app.addsConnection = true
                                app.openSettings(.init(.connections))
                            }
                        }
                    }
                }
                if group == .abilities, !filter.isOn, bot.permissions.internet == .sites { BotSitesGroup(bot: bot, state: internet) }
            }
            AppleExamples(bot: bot)
            if !filter.isOn { BotLimitsGroup(bot: bot) }
        }
        #if os(iOS)
        .modifier(PageSearch(isOn: many || !query.isEmpty, text: $query, prompt: String(localized: "Find a service or a secret")))
        #endif
        .sheet(item: $request) { r in AppleTurnOnSheet(kind: r.kind, botId: r.botId) }
        .task { store.appleHost?.refresh(); await store.refreshAccess() }
        // Another brain needs other websites.
        .task(id: bot.brain) { internet = try? await store.api.botInternet(bot.id) }
    }

    private func items(_ group: AccessGroup) -> [AccessItem] {
        // Here also what this device could offer: the switch starts it.
        group == .apple ? AppleKind.allCases.filter { k in store.appleHost?.kinds.contains(k) == true || group.items(store).contains(.apple(k)) }.map(AccessItem.apple) : group.items(store)
    }

    private func footer(_ group: AccessGroup) -> String? {
        switch group {
        case .abilities: nil
        case .services: String(localized: "\(bot.name) asks before it changes something there, as you set it under Approvals.")
        case .mail: String(localized: "\(bot.name) can search, read and sort the mail of an account that is on. It always asks before it sends.")
        case .calendars: String(localized: "\(bot.name) can read the calendars of an account that is on, also while no Mac is awake. It asks before it adds or changes something, and always before it deletes.")
        case .apple: String(localized: "\(bot.name) asks before it changes something, and always before it sends or deletes.")
        case .secrets: String(localized: "\(bot.name) uses a secret by its name and never sees the value.")
        }
    }

    private func row(_ item: AccessItem) -> some View {
        let state = store.state(of: item)
        return HStack(spacing: Space.m) {
            AccessIcon(item: item)
            VStack(alignment: .leading, spacing: 2) {
                Text(store.title(of: item)).font(item.isSecret ? .acornMono : .acornBody).foregroundStyle(AcornColor.ink)
                if case .ability(let a) = item {
                    Text(a == .network ? InternetWords.detail(bot.permissions, internet) : a.detail).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    if a == .computer, store.allows(item, bot) { AccessStateLine(state: state) }
                } else {
                    AccessStateLine(state: state, showsDot: !item.isSecret)
                }
            }
            Spacer(minLength: Space.s)
            if case .apple(let kind) = item, needsDevice(kind) {
                // The first bot of a kind: the device needs its own yes, with the explanation.
                Button("Turn On…") { request = AppleKindRequest(kind: kind, botId: bot.id) }.buttonStyle(.acornSecondary(small: true)).fixedSize()
                    .accessibilityLabel("Turn on \(store.title(of: item))")
            } else if item == .ability(.network) {
                InternetPicker(bot: bot).environment(\.popUpsAreDrawn, true)
            } else {
                AccessSwitch(item: item, bot: bot, label: store.title(of: item))
            }
        }
        .groupRow(vertical: Space.s + 1)
        .accessibilityElement(children: .contain)
    }

    private func needsDevice(_ kind: AppleKind) -> Bool {
        !store.allows(.apple(kind), bot) && (store.apple?.devices(with: kind).isEmpty ?? true) && store.appleHost?.kinds.contains(kind) == true
    }

    private var allSecrets: some View {
        SettingsRow(icon: "key.horizontal", iconTint: AcornColor.amber, title: String(localized: "Also secrets you add later"), subtitle: String(localized: "Unless a secret is only for some bots.")) {
            Toggle("Also secrets you add later", isOn: Binding(get: { bot.secretIds == nil }, set: { all in
                // Off keeps what it has today.
                let now = store.secrets.filter { store.allows(.secret($0.id), bot) }.map(\.id)
                Task { do { _ = try await store.updateBot(bot.id, BotPatch(secretIds: .some(all ? nil : now))) } catch { store.report(error) } }
            }))
            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
        }
    }
}
