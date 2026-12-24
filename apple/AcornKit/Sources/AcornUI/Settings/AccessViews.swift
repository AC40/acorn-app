import SwiftUI

// Who may use what, seen from every side: a row with a switch on the page of
// a bot, the faces at the end of a row in Settings › Connections, the sheet
// of one thing with all bots, and the table of Settings › Access.

extension BotAbility {
    var title: String {
        switch self {
        case .shell: "Run commands"
        case .network: "Use the internet"
        case .messageBots: "Talk to other bots"
        case .manageBots: "Manage bots"
        case .computer: "Use your Mac"
        }
    }

    var detail: String {
        switch self {
        case .shell: "In its own folder on the server."
        case .network: "Read web pages. With “Run commands” on, commands can reach the internet too."
        case .messageBots: "Send and answer messages between bots."
        case .manageBots: "Create, change and delete other bots."
        case .computer: "See the screen, click and type. It always asks first."
        }
    }

    var symbol: String {
        switch self {
        case .shell: "terminal"
        case .network: "globe"
        case .messageBots: "bubble.left.and.bubble.right"
        case .manageBots: "person.2.badge.gearshape"
        case .computer: "desktopcomputer"
        }
    }
}

/// The groups that things a bot can use are shown in, everywhere the same.
enum AccessGroup: String, CaseIterable, Identifiable {
    case abilities, services, mail, apple, secrets
    var id: String { rawValue }

    var title: String {
        switch self {
        case .abilities: "Abilities"
        case .services: "Services"
        case .mail: "Mail accounts"
        case .apple: "Apple apps"
        case .secrets: "Secrets"
        }
    }

    @MainActor func items(_ store: AcornStore) -> [AccessItem] {
        switch self {
        case .abilities: BotAbility.allCases.map(AccessItem.ability)
        case .services: store.connections.map { .connection($0.id) }
        case .mail: (store.mail?.accounts ?? []).map { .mail($0.id) }
        // Only what some device offers, or what a bot has already.
        case .apple: AppleKind.allCases.filter { k in store.apple?.devices.contains { $0[k].on } == true || !store.bots(with: .apple(k)).isEmpty }.map(AccessItem.apple)
        case .secrets: store.secrets.map { .secret($0.id) }
        }
    }
}

/// How a thing is right now.
struct AccessState: Equatable {
    enum Level { case works, waits, broken, off }
    var level: Level
    var text: String
    var color: Color {
        switch level {
        case .works: AcornColor.moss
        case .waits: AcornColor.amber
        case .broken: AcornColor.rust
        case .off: AcornColor.inkTertiary
        }
    }
}

extension AcornStore {
    func title(of item: AccessItem) -> String {
        switch item {
        case .ability(let a): a.title
        case .mail(let id): mail?.account(id)?.title ?? "Mail account"
        // Beside "Mail accounts", "Mail" alone would be unclear.
        case .apple(let k): k == .mail ? "Mail app" : AppleKindInfo.of(k).title
        case .connection(let id): connections.first { $0.id == id }?.name ?? "Connection"
        case .secret(let id): secrets.first { $0.id == id }?.name ?? "Secret"
        }
    }

    /// What tells two services or accounts with the same name apart: the
    /// account of one, the address of the other. nil when the name is enough.
    func distinction(of item: AccessItem) -> String? {
        switch item {
        case .connection(let id):
            guard let c = connections.first(where: { $0.id == id }) else { return nil }
            let twins = connections.filter { $0.name == c.name }.sorted { $0.id < $1.id }
            guard twins.count > 1 else { return nil }
            func address(_ c: Connection) -> String { c.url.flatMap { URL(string: $0) }.map { ($0.host() ?? "") + ($0.path() == "/" ? "" : $0.path()) } ?? ([c.command ?? ""] + (c.args ?? [])).joined(separator: " ") }
            let own = address(c)
            if !own.isEmpty, twins.count(where: { address($0) == own }) == 1 { return own }
            return twins.firstIndex { $0.id == id }.map { "No. \($0 + 1)" }
        case .mail(let id):
            guard let a = mail?.account(id), let all = mail?.accounts, all.count(where: { $0.title == a.title }) > 1, a.address != a.title else { return nil }
            return a.address
        default: return nil
        }
    }

    func state(of item: AccessItem) -> AccessState {
        switch item {
        case .ability(.computer):
            let macs = devices.filter { $0.computer?.enabled == true }
            guard !macs.isEmpty else { return .init(level: .off, text: "No Mac allows it yet") }
            let ready = macs.filter(\.online)
            return ready.isEmpty ? .init(level: .waits, text: "\(names(macs.map(\.name))) not reachable now") : .init(level: .works, text: "On \(names(ready.map(\.name)))")
        case .ability(let a): return .init(level: .works, text: a.detail)
        case .mail(let id):
            guard let a = mail?.account(id) else { return .init(level: .off, text: "") }
            switch a.status.state {
            case .ok: return .init(level: .works, text: a.statusLine)
            case .connecting, .syncing, .offline: return .init(level: .waits, text: a.statusLine)
            case .signIn: return .init(level: .broken, text: a.statusLine)
            }
        case .apple(let k):
            let sharing = (apple?.devices ?? []).filter { $0[k].on }, works = sharing.filter { $0[k].works }
            if sharing.isEmpty { return .init(level: .off, text: "No device shares it") }
            if works.isEmpty { return .init(level: .broken, text: "\(names(sharing.map(\.name))) must allow it first") }
            let ready = works.filter { $0.online && $0.awake }
            return ready.isEmpty ? .init(level: .waits, text: "From \(names(works.map(\.name))), not reachable now") : .init(level: .works, text: "From \(names(ready.map(\.name)))")
        case .connection(let id):
            guard let c = connections.first(where: { $0.id == id }) else { return .init(level: .off, text: "") }
            let tools = c.tools.isEmpty ? "" : c.tools.count == 1 ? " · 1 tool" : " · \(c.tools.count) tools"
            switch c.status {
            case .ok: return .init(level: .works, text: c.status.label + tools)
            case .unknown: return .init(level: .waits, text: c.status.label + tools)
            case .needsAuth, .error: return .init(level: .broken, text: c.status.label)
            }
        case .secret(let id):
            let s = secrets.first { $0.id == id }
            return .init(level: .works, text: s.map { !$0.label.isEmpty && $0.label != $0.name ? $0.label : $0.valueHint } ?? "")
        }
    }

    private func names(_ list: [String]) -> String { list.formatted(.list(type: .and).locale(Locale(identifier: "en"))) }

    /// All that the access pages show, read again.
    func refreshAccess() async {
        async let c: Void = refreshConnections()
        async let s: Void = refreshSecrets()
        async let a: Void = refreshApple()
        async let d: Void = refreshDevices()
        async let m: Void? = try? refreshMail()
        _ = await (c, s, a, d, m)
    }
}

/// The picture of a thing a bot can use.
struct AccessIcon: View {
    var item: AccessItem
    var size: CGFloat = 28
    @Environment(AcornStore.self) private var store

    var body: some View {
        switch item {
        case .ability(let a): SymbolTile(a.symbol, tint: AcornColor.accent, size: size)
        case .mail: SymbolTile("envelope", tint: AcornColor.sky, size: size)
        case .apple(let k): SymbolTile(AppleKindInfo.of(k).symbol, tint: AppleKindInfo.of(k).tint, size: size)
        case .connection(let id):
            if let c = store.connections.first(where: { $0.id == id }) { ConnectionIcon(c, size: size) }
        case .secret: SymbolTile("key.fill", tint: AcornColor.amber, size: size)
        }
    }
}

/// The dot and the words of a state.
struct AccessStateLine: View {
    var state: AccessState
    var showsDot = true

    var body: some View {
        HStack(spacing: 5) {
            if showsDot { Circle().fill(state.color).frame(width: 6, height: 6).accessibilityHidden(true) }
            Text(state.text).lineLimit(2).multilineTextAlignment(.leading)
        }
        .font(.acornCaption)
        .foregroundStyle(state.level == .broken ? AcornColor.rust : AcornColor.inkSecondary)
    }
}

/// The bots that may use something, as faces. "All bots" and "No bot" in words.
struct BotFaces: View {
    var bots: [Bot]
    var isAll = false
    var size: CGFloat = 22
    #if os(iOS)
    private let most = 2
    #else
    private let most = 4
    #endif

    var body: some View {
        Group {
            if isAll {
                Text("All bots").foregroundStyle(AcornColor.inkSecondary)
            } else if bots.isEmpty {
                Text("No bot").foregroundStyle(AcornColor.inkTertiary)
            } else {
                HStack(spacing: 4) {
                    ForEach(bots.prefix(most)) { BlobView(avatar: $0.avatar, animated: false).frame(width: size, height: size) }
                    if bots.count > most { Text("+\(bots.count - most)").foregroundStyle(AcornColor.inkSecondary) }
                }
            }
        }
        .font(.acornCaption)
        .fixedSize()
    }

    static func words(_ bots: [Bot], isAll: Bool) -> String {
        isAll ? "All bots may use it" : bots.isEmpty ? "No bot may use it" : "For " + bots.map(\.name).formatted(.list(type: .and).locale(Locale(identifier: "en")))
    }
}

/// A row of a thing that bots use: picture, name, state, the bots, an arrow.
struct AccessRow: View {
    var item: AccessItem
    var title: String?
    /// Words in place of the state.
    var note: String?
    @Environment(AcornStore.self) private var store
    @Environment(\.dynamicTypeSize) private var textSize

    var body: some View {
        let state = store.state(of: item), bots = store.bots(with: item), all = store.isEverybodys(item)
        let showsBots = state.level != .off || !bots.isEmpty
        HStack(spacing: Space.m) {
            AccessIcon(item: item, size: 30)
            VStack(alignment: .leading, spacing: 2) {
                Text(title ?? store.title(of: item)).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(2)
                if let d = store.distinction(of: item) { Text(d).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).truncationMode(.middle) }
                AccessStateLine(state: note.map { .init(level: state.level, text: $0) } ?? state, showsDot: state.level != .off && (!item.isAbility || item == .ability(.computer)))
                // Large text needs the whole width.
                if textSize.isAccessibilitySize, showsBots { BotFaces(bots: bots, isAll: all) }
            }
            Spacer(minLength: Space.s)
            if !textSize.isAccessibilitySize, showsBots { BotFaces(bots: bots, isAll: all) }
            RowChevron()
        }
        .padding(.horizontal, Space.m).padding(.vertical, Space.s + 2)
        .contentShape(Rectangle())
        .accessibilityElement(children: .ignore)
        .accessibilityLabel([title ?? store.title(of: item), note ?? state.text, BotFaces.words(bots, isAll: all)].joined(separator: ". "))
        .accessibilityAddTraits(.isButton)
    }
}

/// The switch of one bot for one thing. It shows the wish at once and takes
/// it back when the server refuses.
struct AccessSwitch: View {
    var item: AccessItem
    /// nil: all bots at once.
    var bot: Bot?
    var label: String
    @Environment(AcornStore.self) private var store
    @State private var wish: Bool?

    private var isOn: Bool { bot.map { store.allows(item, $0) } ?? (store.share(of: item) == .all) }

    var body: some View {
        Toggle(label, isOn: Binding(get: { wish ?? isOn }, set: { set($0) }))
            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
            .accessibilityLabel(label)
            .accessibilityIdentifier("access.\(item.id).\(bot?.handle ?? "all")")
    }

    private func set(_ on: Bool) {
        wish = on
        Task {
            do { try await store.setAccess(item, bot: bot, on: on) } catch { store.report(error); Haptics.error() }
            if wish == on { wish = nil }
        }
    }
}

/// All bots with a switch each, for one thing. Saved with each click.
struct AccessPicker: View {
    var item: AccessItem
    var title = "Bots that may use it"
    @Environment(AcornStore.self) private var store

    var body: some View {
        let showsAll = store.bots.count > 1 || item.canBeForAll && !store.bots.isEmpty
        SettingsGroup(title) {
            if showsAll {
                HStack(spacing: Space.m) {
                    SymbolTile("person.2", tint: AcornColor.accent)
                    AllBotsLabel(note: store.allBotsNote(item)).font(.acornBody).foregroundStyle(AcornColor.ink)
                    Spacer(minLength: Space.s)
                    AccessSwitch(item: item, bot: nil, label: "All bots")
                }
                .padding(.horizontal, Space.m).padding(.vertical, 7)
            }
            ForEach(Array(store.bots.enumerated()), id: \.element.id) { i, bot in
                if i > 0 || showsAll { RowDivider(inset: 52) }
                HStack(spacing: Space.m) {
                    BlobView(avatar: bot.avatar, animated: false).frame(width: 28, height: 28)
                    Text(bot.name).font(.acornBody).foregroundStyle(AcornColor.ink)
                    Spacer(minLength: Space.s)
                    AccessSwitch(item: item, bot: bot, label: bot.name)
                }
                .padding(.horizontal, Space.m).padding(.vertical, 7)
            }
            if store.bots.isEmpty, store.hasLoaded { Text("You have no bots yet.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(12) }
        }
    }
}

/// The same switches as rows of a form.
struct AccessToggles: View {
    var item: AccessItem
    @Environment(AcornStore.self) private var store

    var body: some View {
        if store.bots.count > 1 || item.canBeForAll {
            LabeledContent { AccessSwitch(item: item, bot: nil, label: "All bots") } label: { AllBotsLabel(note: store.allBotsNote(item)) }
        }
        ForEach(store.bots) { bot in
            LabeledContent { AccessSwitch(item: item, bot: bot, label: bot.name) } label: {
                HStack(spacing: 8) {
                    BlobView(avatar: bot.avatar, animated: false).frame(width: 20, height: 20)
                    Text(bot.name)
                }
            }
        }
    }
}

/// One thing with its bots: opened from a row of Settings › Access.
struct AccessSheet: View {
    var item: AccessItem
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        SheetScaffold(store.title(of: item), size: CGSize(width: 460, height: min(560, 300 + CGFloat(store.bots.count) * 44)), cancelTitle: nil,
                      confirm: SheetConfirm("Done") { dismiss() }) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    HStack(spacing: Space.m) {
                        AccessIcon(item: item, size: 34)
                        VStack(alignment: .leading, spacing: 2) {
                            // The title of the sheet has one line, a long name needs more.
                            if store.title(of: item).count > 24 { Text(store.title(of: item)).font(item.isSecret ? .acornMono : .acornBody).foregroundStyle(AcornColor.ink) }
                            AccessStateLine(state: store.state(of: item), showsDot: !item.isAbility)
                        }
                    }
                    AccessPicker(item: item)
                }
                .padding(20)
            }
            .background(AcornColor.canvas)
        }
    }
}

extension AccessItem {
    var isAbility: Bool { if case .ability = self { true } else { false } }
}

// MARK: - One bot

/// Bot Settings › Access: all that this bot may use, on one page.
struct BotAccessSection: View {
    var bot: Bot
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var request: AppleKindRequest?
    @State private var query = ""
    @State private var unfolded: Set<AccessGroup> = []

    var body: some View {
        let filter = AccessFilter(query: query)
        let many = AccessGroup.allCases.reduce(0) { $0 + items($1).count } > 24
        VStack(alignment: .leading, spacing: 22) {
            if many { SearchField("Find a service or a secret", text: $query) }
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
                            FoldRow(title: part.foldTitle, note: part.rest.isEmpty ? nil : "\(n) on", inset: 52) {
                                Motion.toggle(opening: !unfolded.contains(group)) { unfolded.formSymmetricDifference([group]) }
                            }
                        }
                        if group == .services, !filter.isOn {
                            if !items.isEmpty { RowDivider(inset: 0) }
                            AddRow("Add a Connection") {
                                app.botSettings = nil
                                app.addsConnection = true
                                app.openSettings(.init(.connections))
                            }
                        }
                    }
                }
            }
            AppleExamples(bot: bot)
        }
        .sheet(item: $request) { r in AppleTurnOnSheet(kind: r.kind, botId: r.botId) }
        .task { store.appleHost?.refresh(); await store.refreshAccess() }
    }

    private func items(_ group: AccessGroup) -> [AccessItem] {
        // Here also what this device could offer: the switch starts it.
        group == .apple ? AppleKind.allCases.filter { k in store.appleHost?.kinds.contains(k) == true || group.items(store).contains(.apple(k)) }.map(AccessItem.apple) : group.items(store)
    }

    private func footer(_ group: AccessGroup) -> String? {
        switch group {
        case .abilities: nil
        case .services: "\(bot.name) asks before it changes something there, as you set it under Approvals."
        case .mail: "\(bot.name) can search, read and sort the mail of an account that is on. It always asks before it sends."
        case .apple: "\(bot.name) asks before it changes something, and always before it sends or deletes."
        case .secrets: "\(bot.name) uses a secret by its name and never sees the value."
        }
    }

    private func row(_ item: AccessItem) -> some View {
        let state = store.state(of: item)
        return HStack(spacing: Space.m) {
            AccessIcon(item: item)
            VStack(alignment: .leading, spacing: 2) {
                Text(store.title(of: item)).font(item.isSecret ? .acornMono : .acornBody).foregroundStyle(AcornColor.ink)
                if case .ability(let a) = item {
                    Text(a.detail).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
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
            } else {
                AccessSwitch(item: item, bot: bot, label: store.title(of: item))
            }
        }
        .padding(.horizontal, Space.m).padding(.vertical, Space.s + 1)
        .accessibilityElement(children: .contain)
    }

    private func needsDevice(_ kind: AppleKind) -> Bool {
        !store.allows(.apple(kind), bot) && (store.apple?.devices(with: kind).isEmpty ?? true) && store.appleHost?.kinds.contains(kind) == true
    }

    private var allSecrets: some View {
        SettingsRow(icon: "key.horizontal", iconTint: AcornColor.amber, title: "Also secrets you add later", subtitle: "Unless a secret is only for some bots.") {
            Toggle("Also secrets you add later", isOn: Binding(get: { bot.secretIds == nil }, set: { all in
                // Off keeps what it has today.
                let now = store.secrets.filter { store.allows(.secret($0.id), bot) }.map(\.id)
                Task { do { _ = try await store.updateBot(bot.id, BotPatch(secretIds: .some(all ? nil : now))) } catch { store.report(error) } }
            }))
            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
        }
    }
}

extension AccessItem {
    var isSecret: Bool { if case .secret = self { true } else { false } }
}

// MARK: - All bots

/// How many rows of a group show before "Show more": with 80 secrets, the
/// page must still show what else there is.
private let firstRows = 8

/// What the user looks for on the page: by name, and by who has it.
struct AccessFilter: Equatable {
    enum Show: String, CaseIterable, Identifiable {
        case everything, some, none
        var id: String { rawValue }
        var title: String {
            switch self {
            case .everything: "Everything"
            case .some: "Only for some bots"
            case .none: "For no bot"
            }
        }
    }

    var query = ""
    var show = Show.everything
    var isOn: Bool { !query.trimmed.isEmpty || show != .everything }

    @MainActor func matches(_ item: AccessItem, _ store: AcornStore) -> Bool {
        switch show {
        case .everything: break
        case .some: if store.share(of: item) != .some { return false }
        case .none: if store.share(of: item) != .none { return false }
        }
        let words = query.lowercased().split(whereSeparator: \.isWhitespace)
        guard !words.isEmpty else { return true }
        var text = store.title(of: item)
        if case .secret(let id) = item, let label = store.secrets.first(where: { $0.id == id })?.label { text += " " + label }
        text = text.lowercased()
        return words.allSatisfy { text.contains($0) }
    }
}

/// A group of the page as it shows now.
struct AccessPart: Identifiable, Equatable {
    var group: AccessGroup
    var items: [AccessItem]
    /// Behind "Show more".
    var rest: [AccessItem]
    /// It has a last row to show more or fewer.
    var folds: Bool
    var id: AccessGroup { group }

    init?(_ group: AccessGroup, all: [AccessItem], open: Bool) {
        guard !all.isEmpty else { return nil }
        self.group = group
        // One or two more rows are not worth a click.
        folds = all.count > firstRows + 2
        items = folds && !open ? Array(all.prefix(firstRows)) : all
        rest = folds && !open ? Array(all.dropFirst(firstRows)) : []
    }

    var foldTitle: String { rest.isEmpty ? "Show Fewer" : "Show \(rest.count) More" }
}

/// Settings › Access: every bot and everything it may use, in one table.
struct AccessView: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var opened: AccessItem?
    @State private var filter = AccessFilter()
    @State private var unfolded: Set<AccessGroup> = []
    /// The room, not the size class: a sheet on the iPad counts as compact.
    @State private var width: CGFloat?
    private var isWide: Bool { width.map { $0 >= 480 } ?? Self.startsWide }
    #if os(iOS)
    private static let startsWide = false
    #else
    private static let startsWide = true
    #endif

    var body: some View {
        let all = AccessGroup.allCases.map { ($0, $0.items(store)) }
        let parts = all.compactMap { group, items in
            AccessPart(group, all: filter.isOn ? items.filter { filter.matches($0, store) } : items, open: unfolded.contains(group))
        }
        VStack(alignment: .leading, spacing: 16) {
            if store.bots.isEmpty, !store.hasLoaded {
                SkeletonRows(count: 6)
            } else if store.bots.isEmpty {
                EmptyStateView(symbol: "person.2", title: "No bots yet", message: "Make a bot, and this page shows what it may use.")
            } else {
                if filter.isOn || all.reduce(0, { $0 + $1.1.count }) > 12 { search }
                if parts.isEmpty {
                    EmptyStateView(symbol: "magnifyingglass", title: "Nothing found", message: "Try another name, or show everything.") {
                        Button("Show Everything") { filter = AccessFilter() }.buttonStyle(.acornSecondary(small: true))
                    }
                } else if isWide {
                    AccessTable(parts: parts, open: { opened = $0 }, fold: fold)
                } else {
                    ForEach(parts) { part in
                        SettingsGroup(part.group.title) {
                            ForEach(Array(part.items.enumerated()), id: \.element) { i, item in
                                if i > 0 { RowDivider(inset: 54) }
                                Button { opened = item } label: { AccessRow(item: item) }.buttonStyle(.acornRow)
                            }
                            if part.folds {
                                RowDivider(inset: 54)
                                FoldRow(title: part.foldTitle, inset: 54) { fold(part.group) }
                            }
                        }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
        .task(id: store.hasLoaded) { await store.refreshAccess() }
        .sheet(item: $opened) { AccessSheet(item: $0) }
    }

    private var search: some View {
        HStack(spacing: Space.s) {
            SearchField("Find a service or a secret", text: $filter.query).accessibilityIdentifier("access.search")
            ChoiceMenu("Show", value: filter.show.title) {
                Picker("Show", selection: $filter.show) { ForEach(AccessFilter.Show.allCases) { Text($0.title).tag($0) } }
                    .pickerStyle(.inline).labelsHidden()
            }
            .fixedSize()
            .accessibilityIdentifier("access.show")
        }
    }

    private func fold(_ group: AccessGroup) {
        Motion.toggle(opening: !unfolded.contains(group)) { unfolded.formSymmetricDifference([group]) }
    }
}

private struct FoldTitle: View {
    var title: String
    var body: some View { Text(title).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.accent) }
}

/// The last row of a long group: "Show 72 More".
struct FoldRow: View {
    var title: String
    var note: String?
    var inset: CGFloat
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack {
                FoldTitle(title: title)
                Spacer(minLength: Space.s)
                if let note { Text(note).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
            }
            .padding(.leading, inset).padding(.trailing, Space.m).padding(.vertical, 12)
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornRow)
    }
}

/// Things down, bots across. The names and "All" stay while the bots scroll
/// sideways, and the bots stay on top while the page scrolls down.
private struct AccessTable: View {
    var parts: [AccessPart]
    var open: (AccessItem) -> Void
    var fold: (AccessGroup) -> Void
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var hovered: String?
    @State private var room: CGFloat = 0

    /// The rows of both halves, which must agree on every height.
    private enum Row: Identifiable {
        case title(AccessGroup), item(AccessItem), fold(AccessPart)
        var id: String {
            switch self {
            case .title(let g): "title." + g.rawValue
            case .item(let i): i.id
            case .fold(let p): "fold." + p.group.rawValue
            }
        }
    }
    /// More bots follow at the right edge.
    @State private var hasMore = false
    private var rows: [Row] { parts.flatMap { [.title($0.group)] + $0.items.map(Row.item) + ($0.folds ? [.fold($0)] : []) } }

    private func height(_ r: Row) -> CGFloat { if case .title = r { 24 + textScaled(16) } else { 14 + textScaled(24) } }
    private var head: CGFloat { 44 + textScaled(32) }
    private var allWidth: CGFloat { max(44, textScaled(46)) }

    /// The narrowest a bot may be. Many bots stand closer.
    /// Ten fit in the window as it opens.
    private var least: CGFloat { store.bots.count > 6 ? max(43, textScaled(43)) : max(58, textScaled(64)) }
    /// The width of a bot. When not all fit, half of one shows at the edge: a
    /// clean cut there would hide that more bots follow.
    private var column: CGFloat {
        guard room > 0, CGFloat(store.bots.count) * least > room + 1 else { return least }
        return max(least, room / (max(1, (room / least - 0.5).rounded(.down)) + 0.5))
    }
    private var overflows: Bool { room > 0 && CGFloat(store.bots.count) * column > room + 1 }

    var body: some View {
        let rows = rows
        // How far the head can go down: to the last row.
        let travel = rows.reduce(0) { $0 + height($1) } - 2 * height(.title(.abilities))
        SettingsGroup(footer: "Choose a name for more. A new connection and a new secret start open for all bots, unless you choose the bots when you add them.") {
            HStack(alignment: .top, spacing: 0) {
                VStack(alignment: .leading, spacing: 0) {
                    HStack(alignment: .bottom, spacing: 0) {
                        Spacer(minLength: 0)
                        if store.bots.count > 1 {
                            VStack(spacing: 4) {
                                Image(systemName: "person.2").font(.system(size: 14, weight: .medium)).foregroundStyle(AcornColor.inkSecondary).frame(height: 28)
                                Text("All").font(.acornMicro).foregroundStyle(AcornColor.inkSecondary).lineLimit(2, reservesSpace: true)
                            }
                            .frame(width: allWidth)
                            .accessibilityHidden(true)
                        }
                    }
                    .padding(.bottom, 6)
                    .frame(height: head, alignment: .bottom)
                    .staysOnTop(travel: travel)
                    ForEach(rows) { r in
                        HStack(spacing: 0) {
                            name(r)
                            if store.bots.count > 1 { all(r).frame(width: allWidth) }
                        }
                        .modifier(TableRow(height: height(r), line: line(r), lit: hovered == r.id, hover: { hover(r, $0) }))
                    }
                }
                .frame(minWidth: 184 + (store.bots.count > 1 ? allWidth : 0), maxWidth: .infinity, alignment: .leading)
                ScrollView(.horizontal, showsIndicators: overflows) {
                    VStack(alignment: .leading, spacing: 0) {
                        HStack(spacing: 0) { ForEach(store.bots) { header($0).frame(width: column) } }
                            .padding(.bottom, 6)
                            .frame(height: head, alignment: .bottom)
                            .staysOnTop(travel: travel)
                        ForEach(rows) { r in
                            HStack(spacing: 0) { ForEach(store.bots) { cell(r, $0).frame(width: column) } }
                                .modifier(TableRow(height: height(r), line: line(r), lit: hovered == r.id, hover: { hover(r, $0) }))
                        }
                    }
                }
                .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
                .onScrollGeometryChange(for: Bool.self) { $0.contentOffset.x + $0.containerSize.width < $0.contentSize.width - 4 } action: { _, more in hasMore = more }
                // More bots follow: the columns fade out at the edge.
                .mask {
                    HStack(spacing: 0) {
                        Color.black
                        LinearGradient(colors: [.black, .black.opacity(hasMore ? 0.1 : 1)], startPoint: .leading, endPoint: .trailing).frame(width: 28)
                    }
                    .animation(Motion.fade, value: hasMore)
                }
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { room = $0 }
                .frame(maxWidth: CGFloat(store.bots.count) * least)
                .layoutPriority(1)
            }
            .padding(.bottom, 6)
        }
    }

    /// A title has no line over it: its space parts the groups.
    private func line(_ r: Row) -> Bool { if case .title = r { false } else { true } }

    private func hover(_ r: Row, _ over: Bool) {
        if case .title = r { return }
        if over { hovered = r.id } else if hovered == r.id { hovered = nil }
    }

    // MARK: The first columns

    @ViewBuilder private func name(_ r: Row) -> some View {
        switch r {
        case .title(let g):
            Text(g.title).acornSectionLabel().padding(.horizontal, Space.m).padding(.bottom, 6)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomLeading)
                .accessibilityAddTraits(.isHeader)
        case .fold(let part):
            Button { fold(part.group) } label: {
                FoldTitle(title: part.foldTitle).padding(.leading, Space.m + 22 + Space.s)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("access.fold.\(part.group.rawValue)")
        case .item(let item):
            let state = store.state(of: item)
            Button { open(item) } label: {
                HStack(spacing: Space.s) {
                    AccessIcon(item: item, size: 22)
                    VStack(alignment: .leading, spacing: 0) {
                        Text(store.title(of: item)).font(item.isSecret ? .acornMono : .acornCallout).foregroundStyle(AcornColor.ink)
                            .lineLimit(1).truncationMode(.middle).minimumScaleFactor(0.8)
                        if let d = store.distinction(of: item) { Text(d).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).lineLimit(1).truncationMode(.middle) }
                    }
                    if state.level != .works { Circle().fill(state.color).frame(width: 6, height: 6) }
                    Spacer(minLength: 0)
                }
                .padding(.leading, Space.m)
                .frame(maxHeight: .infinity)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(store.title(of: item) + (state.text.isEmpty ? "" : ". " + state.text))
            .accessibilityLabel("\(store.title(of: item)). \(state.text). \(BotFaces.words(store.bots(with: item), isAll: store.isEverybodys(item)))")
        }
    }

    @ViewBuilder private func all(_ r: Row) -> some View {
        switch r {
        case .title, .fold: Color.clear
        case .item(let item): AccessCell(item: item, bot: nil)
        }
    }

    // MARK: The bots

    @ViewBuilder private func cell(_ r: Row, _ bot: Bot) -> some View {
        switch r {
        case .title: Color.clear
        case .item(let item): AccessCell(item: item, bot: bot)
        case .fold(let part):
            // What the hidden rows hold for this bot.
            let n = part.rest.count { store.allows($0, bot) }
            Text(part.rest.isEmpty ? "" : "+\(n)").font(.acornMicro).foregroundStyle(n > 0 ? AcornColor.inkSecondary : AcornColor.inkTertiary)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .help("\(bot.name) has \(n) of these \(part.rest.count)")
                .accessibilityLabel("\(bot.name) has \(n) of \(part.rest.count) more")
        }
    }

    private func header(_ bot: Bot) -> some View {
        Button { app.openBotSettings(bot.id, .access) } label: {
            VStack(spacing: 4) {
                BlobView(avatar: bot.avatar, animated: false).frame(width: 28, height: 28)
                Text(bot.name).font(.acornMicro).foregroundStyle(AcornColor.inkSecondary)
                    .lineLimit(2, reservesSpace: true).multilineTextAlignment(.center).truncationMode(.tail)
            }
            .padding(.horizontal, 1)
            .frame(maxWidth: .infinity)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help("Settings of \(bot.name)")
        .accessibilityLabel("Settings of \(bot.name)")
    }
}

/// One half of a row. The light under the pointer is a plain band, so that both
/// halves look like one.
private struct TableRow: ViewModifier {
    var height: CGFloat
    var line: Bool
    var lit: Bool
    var hover: (Bool) -> Void

    func body(content: Content) -> some View {
        content
            .frame(maxWidth: .infinity, minHeight: height, maxHeight: height)
            .background { Rectangle().fill(AcornColor.control).opacity(lit ? 1 : 0) }
            .overlay(alignment: .top) { if line { Divider() } }
            .onHover(perform: hover)
    }
}

/// One crossing of the table: may this bot use this thing? Without a bot: all of them.
private struct AccessCell: View {
    var item: AccessItem
    var bot: Bot?
    @Environment(AcornStore.self) private var store
    @State private var wish: Bool?
    @State private var hovered = false

    private var share: AcornStore.Share {
        if let wish { return wish ? .all : .none }
        return bot.map { store.allows(item, $0) ? .all : .none } ?? store.share(of: item)
    }

    var body: some View {
        let share = share, who = bot?.name ?? "All bots"
        Button { set(share != .all) } label: {
            ShareMark(share: share, tint: bot == nil ? AcornColor.accent : AcornColor.moss, hovered: hovered)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovered = $0 }
        .animation(Motion.gentle(Motion.quick), value: share)
        .help(bot == nil ? (share == .all ? "Turn off for all bots" : "Turn on for all bots") : "\(who): \(store.title(of: item)) is \(share == .all ? "on" : "off")")
        .accessibilityLabel("\(store.title(of: item)) for \(who)")
        .accessibilityValue(share == .all ? "On" : share == .some ? "Some" : "Off")
        .accessibilityAddTraits(.isToggle)
        .accessibilityIdentifier("access.\(item.id).\(bot?.handle ?? "all")")
    }

    private func set(_ on: Bool) {
        wish = on
        Task {
            do { try await store.setAccess(item, bot: bot, on: on) } catch { store.report(error); Haptics.error() }
            if wish == on { wish = nil }
        }
    }
}
