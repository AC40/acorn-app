import AcornSpeech
import SwiftUI

// Settings › Overview: what Acorn can do, what of it is on and for whom, and
// what needs the user. A new feature gets a case in `AppFeature`; that is all
// it needs to show up here.

/// The parts of Acorn that a user turns on, sets up, or can forget about.
enum AppFeature: String, CaseIterable, Identifiable {
    /// The ones with a switch, see `feature`.
    case routines, meetings, tasks, pages, skills, voice, channels
    case chief, computer
    case safety, fallback, spending, backups
    case suggestions, quickMessage, appLock
    var id: String { rawValue }

    static var here: [AppFeature] {
        #if os(macOS)
        allCases
        #else
        allCases.filter { $0 != .computer && $0 != .quickMessage }
        #endif
    }

    /// Set for a part that can be turned off as a whole.
    var feature: Feature? { Feature(rawValue: rawValue) }
    var isPlural: Bool { self != .voice }

    var title: String {
        switch self {
        case .chief: String(localized: "Chief of Staff")
        case .routines: String(localized: "Routines")
        case .meetings: String(localized: "Meetings")
        case .tasks: String(localized: "Background tasks")
        case .pages: String(localized: "Pages")
        case .skills: String(localized: "Skills")
        case .voice: String(localized: "Voice")
        case .channels: String(localized: "Channels")
        case .computer: String(localized: "Computer use")
        case .safety: String(localized: "Safety check")
        case .fallback: String(localized: "Fallback brain")
        case .spending: String(localized: "Spending limits")
        case .backups: String(localized: "Automatic backups")
        case .suggestions: String(localized: "Suggested messages")
        case .quickMessage: String(localized: "Quick message")
        case .appLock: String(localized: "App lock")
        }
    }

    /// What it is, for somebody who does not use it yet.
    var purpose: String {
        switch self {
        case .chief: String(localized: "A bot that watches your mail and dates and writes one brief a day")
        case .routines: String(localized: "Work that starts by itself, at a time or when something happens")
        case .meetings: String(localized: "A bot joins your calls and writes the notes")
        case .tasks: String(localized: "Bots work on several things at once, beside the chat")
        case .pages: String(localized: "Documents, trackers and small apps that bots make and keep up to date")
        case .skills: String(localized: "Written instructions that any bot can follow")
        case .voice: String(localized: "Calls with a bot, dictation, and answers read aloud")
        case .channels: String(localized: "Write to your bots from Telegram or Slack, or by mail")
        case .computer: String(localized: "Bots see your screen, click and type, with your OK")
        case .safety: String(localized: "A second model looks at risky actions")
        case .fallback: String(localized: "Another brain takes over when one cannot work")
        case .spending: String(localized: "The most your bots may cost in a month")
        case .backups: String(localized: "The server saves everything by itself")
        case .suggestions: String(localized: "Your next message, in gray in the empty field")
        case .quickMessage: String(localized: "Write to a bot from any app with one key")
        case .appLock: String(localized: "Acorn opens only for you")
        }
    }

    var symbol: String {
        switch self {
        case .chief: "briefcase"
        case .routines: "clock.arrow.circlepath"
        case .meetings: "person.wave.2"
        case .tasks: "square.stack.3d.up"
        case .pages: "doc.richtext"
        case .skills: "sparkles"
        case .voice: "waveform"
        case .channels: "bubble.left.and.bubble.right"
        case .computer: "desktopcomputer"
        case .safety: "checkmark.shield"
        case .fallback: "arrow.triangle.swap"
        case .spending: "dollarsign.circle"
        case .backups: "externaldrive.badge.timemachine"
        case .suggestions: "text.cursor"
        case .quickMessage: "bolt"
        case .appLock: "lock"
        }
    }

    var tint: Color {
        switch self {
        case .chief, .safety, .backups, .appLock, .skills: AcornColor.moss
        case .routines, .channels, .suggestions, .pages: AcornColor.sky
        case .tasks: AcornColor.accent
        case .meetings, .fallback: AcornColor.plum
        case .voice: AcornColor.rust
        case .computer: AcornColor.inkSecondary
        case .quickMessage, .spending: AcornColor.amber
        }
    }
}

/// A feature as it is right now.
struct FeatureState {
    var isOn: Bool
    /// "8 active", "Joins calendar meetings".
    var text: String?
    var bots: [Bot] = []
}

/// Something that does not work, with the place where it is repaired.
struct Trouble: Identifiable {
    enum Icon { case item(AccessItem), symbol(String, Color) }
    var id: String
    var icon: Icon
    var title: String
    var text: String
    /// The place in Settings.
    var target: SettingsTarget
}

struct OverviewView: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @AppStorage(SuggestedMessage.key) private var suggests = true
    @State private var chiefs: Set<String>?
    @State private var safety: SafetySettings?
    @State private var loaded = false
    @State private var allBots = false
    private let speech = SpeechCenter.shared
    /// The services of a bot that show in its line.
    #if os(macOS)
    private static let icons = 5
    #else
    private static let icons = 3
    #endif

    var body: some View {
        let states = AppFeature.here.filter { $0.feature == nil }.compactMap { f in state(f).map { (f, $0) } }
        let on = states.filter(\.1.isOn), off = states.filter { !$0.1.isOn }
        let troubles = troubles
        VStack(alignment: .leading, spacing: 22) {
            if !troubles.isEmpty {
                SettingsGroup(String(localized: "Needs attention")) {
                    ForEach(Array(troubles.enumerated()), id: \.element.id) { i, t in
                        if i > 0 { RowDivider(inset: 54) }
                        Button { app.openSettings(t.target) } label: { line(picture(t.icon), t.title, t.text, tint: AcornColor.rust) { EmptyView() } }.buttonStyle(.acornRow)
                    }
                }
                .transition(.reveal)
            }
            if !store.bots.isEmpty {
                // Many bots must not push the features off the page.
                let folds = store.bots.count > 6
                SettingsGroup(String(localized: "Your bots")) {
                    ForEach(Array(store.bots.prefix(folds && !allBots ? 4 : store.bots.count).enumerated()), id: \.element.id) { i, bot in
                        if i > 0 { RowDivider(inset: 54) }
                        Button { app.openBotSettings(bot.id, .profile) } label: { botRow(bot) }.buttonStyle(.acornRow)
                            .accessibilityIdentifier("overview.bot.\(bot.handle)")
                    }
                    if folds {
                        RowDivider(inset: 54)
                        FoldRow(title: allBots ? String(localized: "Show Fewer") : String(localized: "Show \(store.bots.count - 4) More"), inset: 54) { Motion.toggle(opening: !allBots) { allBots.toggle() } }
                    }
                }
            }
            if loaded {
                switches
                features(String(localized: "Also in use"), on)
                features(String(localized: "Not in use"), off)
            } else {
                SkeletonRows(count: 6, avatar: true)
            }
        }
        .animation(Motion.standard, value: troubles.map(\.id))
        // Without the server, nothing is known: then no list of what is off.
        .task(id: store.hasLoaded) { if store.hasLoaded { await load() } }
    }

    private func load() async {
        store.appleHost?.refresh()
        async let access: Void = store.refreshAccess()
        async let channels: Void = store.refreshChannels()
        async let routines: Void = store.refreshRoutines()
        async let turns: Void = store.loadTurnSettings()
        async let spending: Void = store.loadSpending()
        async let backups: Void? = try? store.refreshBackups()
        async let meetings: Void = store.meetings.loadSetup()
        async let info = speech.loadInfo(store)
        async let check = try? store.api.safetySettings()
        async let found = findChiefs()
        safety = await check
        let known = await found
        _ = await (access, channels, routines, turns, spending, backups, meetings, info)
        guard !Task.isCancelled else { return }
        withAnimation(Motion.standard) { chiefs = known; loaded = true }
    }

    /// The bots that are Chief of Staff. Nil when the server did not say it
    /// of every bot and no other one is.
    private func findChiefs() async -> Set<String>? {
        let api = store.api
        return await withTaskGroup(of: (String, Bool?).self) { group in
            for id in store.bots.map(\.id) { group.addTask { (id, try? await api.chief(id).on) } }
            var found: Set<String> = [], knowsAll = true
            for await (id, on) in group {
                if on == true { found.insert(id) }
                if on == nil { knowsAll = false }
            }
            return found.isEmpty && !knowsAll ? nil : found
        }
    }

    // MARK: Rows

    @ViewBuilder private func picture(_ icon: Trouble.Icon) -> some View {
        switch icon {
        case .item(let item): AccessIcon(item: item, size: 30)
        case .symbol(let name, let tint): SymbolTile(name, tint: tint, size: 30)
        }
    }

    private func line(_ icon: some View, _ title: String, _ text: String?, tint: Color = AcornColor.inkSecondary, @ViewBuilder trailing: () -> some View) -> some View {
        HStack(spacing: Space.m) {
            icon
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                if let text { Text(text).font(.acornCaption).foregroundStyle(tint).lineLimit(2) }
            }
            .multilineTextAlignment(.leading)
            Spacer(minLength: Space.s)
            trailing()
            RowChevron()
        }
        .groupRow(vertical: Space.s + 2)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }

    private func botRow(_ bot: Bot) -> some View {
        let uses = [AccessGroup.services, .mail, .calendars, .apple].flatMap { $0.items(store) }.filter { store.allows($0, bot) }
        let own = BotOwn.allCases.filter { store.owns($0, bot) }.map(\.short)
        // "Default" alone says nothing: then the name of what it runs on.
        let model = bot.brain.model == "default" ? nil : store.modelName(for: bot.brain)
        let words = [model ?? store.sourceName(for: bot.brain), bot.approvalPreset.title] + own
        return line(BlobView(avatar: bot.avatar, animated: false).frame(width: 30, height: 30), bot.name, words.joined(separator: "\u{00A0}· ")) {
            HStack(spacing: 4) {
                ForEach(uses.prefix(Self.icons)) { AccessIcon(item: $0, size: 20) }
                if uses.count > Self.icons { Text("+\(uses.count - Self.icons)").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize() }
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(String(localized: "Uses \((uses.isEmpty ? String(localized: "no connections") : uses.map(store.title(of:)).joined(separator: ", ")))"))
        }
    }

    /// The parts of Acorn with their switches. The name leads to the part.
    private var switches: some View {
        SettingsGroup(String(localized: "Features"), footer: String(localized: "What you turn off is gone from Acorn on all your devices, and your bots cannot use it. Nothing is deleted.")) {
            ForEach(Array(Feature.allCases.enumerated()), id: \.element) { i, f in
                if i > 0 { RowDivider(inset: 54) }
                let on = store.has(f), s = state(f.shown)
                HStack(spacing: Space.m) {
                    Button { open(f.shown, s?.bots ?? []) } label: {
                        HStack(spacing: Space.m) {
                            SymbolTile(f.shown.symbol, tint: on ? f.shown.tint : AcornColor.inkTertiary, size: 30)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(f.shown.title).font(.acornBody.weight(.medium)).foregroundStyle(on ? AcornColor.ink : AcornColor.inkSecondary)
                                Text(on && s?.isOn == true ? s?.text ?? f.shown.purpose : f.shown.purpose).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2)
                            }
                            .multilineTextAlignment(.leading)
                            Spacer(minLength: Space.s)
                            if on, let bots = s?.bots, !bots.isEmpty { BotFaces(bots: bots) }
                        }
                        .contentShape(Rectangle())
                        .accessibilityElement(children: .combine)
                    }
                    .buttonStyle(.plain)
                    .allowsHitTesting(on)
                    .accessibilityIdentifier("overview.\(f.rawValue)")
                    FeatureSwitch(feature: f)
                }
                .groupRow(vertical: Space.s + 2)
                .animation(Motion.quick, value: on)
            }
        }
    }

    @ViewBuilder private func features(_ title: String, _ list: [(AppFeature, FeatureState)]) -> some View {
        if !list.isEmpty {
            SettingsGroup(title) {
                ForEach(Array(list.enumerated()), id: \.element.0) { i, entry in
                    if i > 0 { RowDivider(inset: 54) }
                    let (f, s) = entry
                    Button { open(f, s.bots) } label: {
                        line(SymbolTile(f.symbol, tint: s.isOn ? f.tint : AcornColor.inkTertiary, size: 30), f.title, s.isOn ? s.text ?? f.purpose : f.purpose) {
                            if !s.bots.isEmpty { BotFaces(bots: s.bots) }
                        }
                    }
                    .buttonStyle(.acornRow)
                    .accessibilityIdentifier("overview.\(f.rawValue)")
                }
            }
        }
    }

    // MARK: State

    /// Nil when the server did not say it: a part that runs must not stand under "Not in use".
    private func state(_ f: AppFeature) -> FeatureState? {
        switch f {
        case .chief:
            guard let chiefs else { return nil }
            return .init(isOn: !chiefs.isEmpty, bots: store.bots.filter { chiefs.contains($0.id) })
        case .routines:
            let on = store.routines.filter(\.enabled), ids = Set(on.map(\.botId))
            return .init(isOn: !on.isEmpty, text: String(localized: "\(on.count) active"), bots: store.bots.filter { ids.contains($0.id) })
        case .meetings:
            guard let m = store.meetings.setup else { return nil }
            return .init(isOn: m.joiner.state == .ready || !store.meetings.meetings.isEmpty, text: m.settings.autoJoin ? String(localized: "Joins the meetings in your calendar") : String(localized: "Joins when you ask"),
                         bots: store.bots.filter { $0.id == m.settings.botId })
        case .tasks:
            let n = store.openTasks.count
            return .init(isOn: n > 0, text: n == 1 ? String(localized: "1 running") : String(localized: "\(n) running"))
        case .pages:
            let n = store.pages.count
            return .init(isOn: n > 0, text: n == 1 ? String(localized: "1 page") : String(localized: "\(n) pages"))
        case .skills:
            let n = store.skills.count
            return .init(isOn: n > 0, text: n == 1 ? String(localized: "1 skill") : String(localized: "\(n) skills"))
        case .voice:
            guard let info = speech.info else { return nil }
            return .init(isOn: info.status.state == .ready, text: info.settings.voiceNameNow.map { String(localized: "Speaks as \($0)") })
        case .channels:
            let on = store.channels.filter(\.enabled), ids = Set(on.map(\.botId))
            return .init(isOn: !on.isEmpty, text: on.map(\.name).joined(separator: ", "), bots: store.bots.filter { ids.contains($0.id) })
        case .computer:
            let macs = store.devices.filter { $0.computer?.enabled == true }, bots = store.bots(with: .ability(.computer))
            return .init(isOn: !macs.isEmpty, text: bots.isEmpty ? String(localized: "On \(macs.map(\.name).joined(separator: ", ")), but no bot may use it") : String(localized: "On \(macs.map(\.name).joined(separator: ", "))"), bots: bots)
        case .safety:
            guard let safety else { return nil }
            return .init(isOn: safety.review != .off, text: safety.review == .decide ? String(localized: "Allows, stops, or asks you") : String(localized: "Advises, you decide"))
        case .fallback:
            guard let turns = store.turnSettings else { return nil }
            let own = store.bots.filter { $0.fallback?.mode == .own }
            return .init(isOn: turns.fallback != nil || !own.isEmpty, text: turns.fallback.map(store.brainName) ?? String(localized: "Only for some bots"))
        case .spending:
            guard let s = store.spending else { return nil }
            let ids = Set(s.bots.filter { $0.limitUsd != nil }.map(\.botId))
            return .init(isOn: s.limitUsd != nil || !ids.isEmpty, text: s.limitUsd.map { String(localized: "\(UsageText.money(s.spentUsd)) of \(SpendingText.dollars($0)) this month") } ?? String(localized: "Only for some bots"),
                         bots: store.bots.filter { ids.contains($0.id) })
        case .backups:
            guard let s = store.backups?.settings else { return nil }
            return .init(isOn: s.every != .off, text: s.every == .weekly ? String(localized: "Weekly at \(s.time)") : String(localized: "Daily at \(s.time)"))
        case .suggestions: return .init(isOn: suggests)
        case .quickMessage:
            #if os(macOS)
            let key = QuickMessageCenter.shared.key.setting
            return .init(isOn: key.isOn, text: String(localized: "\(key.combo.display) in any app"))
            #else
            return .init(isOn: false)
            #endif
        case .appLock:
            return .init(isOn: app.system?.lock.settings.isOn == true)
        }
    }

    private var troubles: [Trouble] {
        var list: [Trouble] = []
        func check(_ items: [AccessItem], _ what: (AccessItem) -> SettingsTarget) {
            for item in items {
                let s = store.state(of: item)
                if s.level == .broken, !store.bots(with: item).isEmpty { list.append(.init(id: item.id, icon: .item(item), title: store.title(of: item), text: s.text, target: what(item))) }
            }
        }
        check(AccessGroup.mail.items(store)) { _ in .init(.connections, group: String(localized: "Mail accounts")) }
        check(AccessGroup.calendars.items(store)) { _ in .init(.connections, group: String(localized: "Calendars")) }
        check(AccessGroup.services.items(store)) { _ in .init(.connections, group: String(localized: "Services")) }
        check(AccessGroup.apple.items(store)) { _ in .init(.connections, group: String(localized: "Apple apps")) }
        for c in store.channels where store.has(.channels) && c.enabled && [.error, .needsSignIn].contains(c.status.state) {
            list.append(.init(id: "channel." + c.id, icon: .symbol(c.symbol, c.tint), title: c.name, text: c.status.message ?? c.status.state.label, target: .init(.channels)))
        }
        // Allowed, but there is nothing behind it: the bot asks in vain.
        for kind in AppleKind.allCases {
            let bots = store.bots(with: .apple(kind))
            guard !bots.isEmpty, store.apple != nil, store.state(of: .apple(kind)).level == .off else { continue }
            list.append(.init(id: "empty." + kind.rawValue, icon: .item(.apple(kind)), title: store.title(of: .apple(kind)),
                              text: String(localized: "\(bots.map(\.name).allOf) may use it, but no device shares it"), target: .init(.connections, group: String(localized: "Apple apps"))))
        }
        if let disk = store.disk, disk.level != .ok {
            list.append(.init(id: "disk", icon: .symbol("internaldrive", AcornColor.rust), title: String(localized: "The disk of the server is nearly full"),
                              text: String(localized: "\(BackupSettingsView.size(disk.free)) free"), target: .init(.backup, group: String(localized: "Disk of the server"))))
        }
        if let copies = store.backups?.offsite, copies.needsAttention {
            list.append(.init(id: "offsite", icon: .symbol("externaldrive.badge.xmark", AcornColor.rust), title: String(localized: "Backups are not copied"),
                              text: copies.message ?? String(localized: "No copy for days"), target: .init(.backup, group: String(localized: "Copy to another place"))))
        }
        return list
    }

    // MARK: Open

    private func open(_ f: AppFeature, _ bots: [Bot]) {
        switch f {
        case .chief:
            guard let bot = bots.first ?? app.selectedBot ?? store.bots.first else { return }
            app.openBotSettings(bot.id, .chief)
        case .routines: app.openLibrary(.routines)
        case .meetings: app.openSettings(.init(.meetings))
        case .tasks: app.openLibrary(.tasks)
        case .pages: app.openLibrary(.pages)
        case .skills: app.openLibrary(.skills)
        case .voice: app.openSettings(.init(.voice))
        case .channels: app.openSettings(.init(.channels))
        case .computer: app.openSettings(.init(.thisMac))
        case .safety: app.openSettings(.init(.rules, group: String(localized: "Safety check")))
        case .fallback: app.openSettings(.init(.agents, group: String(localized: "When a brain can’t work")))
        case .spending: app.openLibrary(.usage)
        case .backups: app.openSettings(.init(.backup, group: String(localized: "Automatic backups")))
        case .suggestions: app.openSettings(.init(.appearance, group: String(localized: "Message field"), row: String(localized: "Suggest the next message")))
        case .quickMessage: app.openSettings(.init(.shortcuts, group: String(localized: "Quick message")))
        case .appLock: app.openSettings(.init(.appLock))
        }
    }
}

// MARK: - Settings a bot has for itself

/// What a bot can have in its own way, instead of the setting for all bots.
enum BotOwn: String, CaseIterable, Identifiable {
    case voice, fallback, spending, notifications, limits
    var id: String { rawValue }

    /// The words for it in a line about the bot.
    var short: String {
        switch self {
        case .voice: String(localized: "own voice")
        case .fallback: String(localized: "own fallback")
        case .spending: String(localized: "own limit")
        case .notifications: String(localized: "muted")
        case .limits: String(localized: "own limits")
        }
    }

    /// Where the setting for all bots is; nil for the Usage page.
    var target: SettingsTarget? {
        switch self {
        case .voice: SettingsTarget(.voice)
        case .fallback: SettingsTarget(.agents, group: String(localized: "When a brain can’t work"))
        case .spending: nil
        case .notifications: SettingsTarget(.notifications)
        case .limits: SettingsTarget(.limits)
        }
    }

    var section: BotSettingsSection { self == .fallback || self == .spending ? .brain : self == .limits ? .access : .profile }
}

extension AcornStore {
    func owns(_ what: BotOwn, _ bot: Bot) -> Bool {
        switch what {
        case .voice: !(bot.voice?.id ?? "").isEmpty || !(bot.voice?.system ?? "").isEmpty
        case .fallback: (bot.fallback?.mode ?? .default) != .default
        case .spending: spending?.bot(bot.id)?.limitUsd != nil
        case .notifications: isMuted(bot.id)
        case .limits: bot.limits != nil
        }
    }
}

/// The last line of a group in a bot's settings: is this the setting for all
/// bots, or the bot's own? With the way to the first, or back to it.
struct BotOwnNote: View {
    var what: BotOwn
    var bot: Bot
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    var body: some View {
        let own = store.owns(what, bot)
        RowDivider()
        HStack(spacing: 6) {
            Circle().fill(own ? AcornColor.accent : AcornColor.inkTertiary).frame(width: 6, height: 6).accessibilityHidden(true)
            Text(own ? "Only for \(bot.name)" : what == .spending ? "Counts toward the limit for all bots" : "Same as for all bots").foregroundStyle(own ? AcornColor.ink : AcornColor.inkSecondary)
            Spacer(minLength: Space.s)
            if own {
                Button(what == .spending ? "Remove" : "Use the Setting for All Bots", action: reset).buttonStyle(.acornLink).accessibilityIdentifier("own.reset.\(what.rawValue)")
            } else if let target = what.target {
                Button("Settings › \(target.section.title)") { app.botSettings = nil; app.openSettings(target) }.buttonStyle(.acornLink)
            } else {
                Button("Usage") { app.botSettings = nil; app.openLibrary(.usage) }.buttonStyle(.acornLink)
            }
        }
        .font(.acornCaption)
        .groupRow(vertical: 9)
        .animation(Motion.quick, value: own)
    }

    private func reset() {
        Task {
            do {
                switch what {
                case .voice: _ = try await store.updateBot(bot.id, BotPatch(voice: .some(nil)))
                case .fallback: _ = try await store.updateBot(bot.id, BotPatch(fallback: .init(mode: .default)))
                case .spending: try await store.setSpendingLimit(nil, bot: bot.id)
                case .notifications: try await store.setMuted(bot.id, false)
                case .limits: _ = try await store.updateBot(bot.id, BotPatch(limits: BotLimits()))
                }
            } catch { store.report(error) }
        }
    }
}

/// On the page for all bots: the bots that do it in their own way.
struct BotsWithOwn: View {
    var what: BotOwn
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    var body: some View {
        let bots = store.bots.filter { store.owns(what, $0) }
        if !bots.isEmpty {
            SettingsGroup(what == .notifications ? String(localized: "Muted bots") : String(localized: "Bots with their own")) {
                ForEach(Array(bots.enumerated()), id: \.element.id) { i, bot in
                    if i > 0 { RowDivider(inset: 52) }
                    Button { app.openBotSettings(bot.id, what.section) } label: {
                        HStack(spacing: Space.m) {
                            BlobView(avatar: bot.avatar, animated: false).frame(width: 28, height: 28)
                            Text(bot.name).font(.acornBody).foregroundStyle(AcornColor.ink)
                            Spacer(minLength: Space.s)
                            Text(value(bot)).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                            RowChevron()
                        }
                        .groupRow(vertical: 7)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.acornRow)
                }
            }
        }
    }

    private func value(_ bot: Bot) -> String {
        switch what {
        case .voice: bot.voice?.name ?? bot.voice?.systemName ?? String(localized: "Own voice")
        case .fallback: bot.fallback?.mode == .off ? String(localized: "None (brain)", defaultValue: "None") : bot.fallback?.brain.map(store.brainName) ?? String(localized: "Own")
        case .spending:
            store.spending?.bot(bot.id).map { String(localized: "\(UsageText.money($0.spentUsd)) of \(SpendingText.dollars($0.limitUsd ?? 0))") } ?? ""
        case .notifications: String(localized: "Off")
        case .limits: bot.limits?.memory.map { $0 == 0 ? String(localized: "No memory limit") : LimitWords.bytes($0) } ?? String(localized: "Own")
        }
    }
}
