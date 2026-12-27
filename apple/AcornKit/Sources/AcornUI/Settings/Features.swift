import AcornSpeech
import SwiftUI

// Settings › Features: the parts of Acorn that can be on or off, and which
// bots use them. A new one gets a case in `AppFeature`.

enum AppFeature: String, CaseIterable, Identifiable {
    /// The ones with a switch, see `feature`.
    case routines, meetings, tasks, pages, skills, voice, channels
    case chief, computer
    var id: String { rawValue }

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
        case .computer: String(localized: "Computer Use")
        }
    }

    /// What it is, for somebody who does not use it yet.
    var purpose: String {
        switch self {
        case .chief: String(localized: "One bot tracks your email, calendar, and open tasks")
        case .routines: String(localized: "Bots work on a schedule or after an event")
        case .meetings: String(localized: "Bots join your calls and take notes")
        case .tasks: String(localized: "Bots work on several things at once")
        case .pages: String(localized: "Documents, trackers and small apps made by bots")
        case .skills: String(localized: "Instructions that every bot can follow")
        case .voice: String(localized: "Calls, dictation and reading aloud")
        case .channels: String(localized: "Message your bots on Telegram, Slack, and email")
        case .computer: String(localized: "Bots see the screen, click and type on your Mac")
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
        }
    }

    var tint: Color {
        switch self {
        case .chief, .skills: AcornColor.moss
        case .routines, .channels, .pages: AcornColor.sky
        case .tasks: AcornColor.accent
        case .meetings: AcornColor.plum
        case .voice: AcornColor.rust
        case .computer: AcornColor.inkSecondary
        }
    }
}

struct FeaturesView: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var chiefs: Set<String> = []

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            SettingsGroup(footer: String(localized: "Turning a feature off hides it on all your devices. Nothing is deleted.")) {
                ForEach(Array(Feature.allCases.enumerated()), id: \.element) { i, f in
                    if i > 0 { RowDivider(inset: 54) }
                    let on = store.has(f)
                    HStack(spacing: Space.m) {
                        Button { open(f.shown) } label: { label(f.shown, isOn: on, bots: on ? bots(f.shown) : []) }
                            .buttonStyle(.plain)
                            .allowsHitTesting(on)
                            .accessibilityIdentifier("features.\(f.rawValue)")
                        FeatureSwitch(feature: f)
                    }
                    .groupRow(vertical: Space.s + 2)
                    .settingsMark(f.shown.title)
                    .animation(Motion.quick, value: on)
                }
            }
            SettingsGroup(String(localized: "Per bot")) {
                link(.chief)
                #if os(macOS)
                RowDivider(inset: 54)
                link(.computer)
                #endif
            }
        }
        .task(id: store.hasLoaded) { if store.hasLoaded { await load() } }
    }

    private func label(_ f: AppFeature, isOn: Bool, bots: [Bot]) -> some View {
        HStack(spacing: Space.m) {
            SymbolTile(f.symbol, tint: isOn ? f.tint : AcornColor.inkTertiary, size: 30)
            VStack(alignment: .leading, spacing: 2) {
                Text(f.title).font(.acornBody).foregroundStyle(isOn ? AcornColor.ink : AcornColor.inkSecondary)
                Text(f.purpose).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2)
            }
            .multilineTextAlignment(.leading)
            Spacer(minLength: Space.s)
            if !bots.isEmpty { BotFaces(bots: bots) }
        }
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }

    private func link(_ f: AppFeature) -> some View {
        Button { open(f) } label: {
            HStack(spacing: Space.m) {
                label(f, isOn: true, bots: bots(f))
                RowChevron()
            }
            .groupRow(vertical: Space.s + 2)
        }
        .buttonStyle(.acornRow)
        .settingsMark(f.title)
        .accessibilityIdentifier("features.\(f.rawValue)")
    }

    /// The bots that use it now.
    private func bots(_ f: AppFeature) -> [Bot] {
        let ids: Set<String> = switch f {
        case .chief: chiefs
        case .routines: Set(store.routines.filter(\.enabled).map(\.botId))
        case .meetings: Set([store.meetings.setup?.settings.botId].compactMap(\.self))
        case .channels: Set(store.channels.filter(\.enabled).map(\.botId))
        case .computer: Set(store.bots(with: .ability(.computer)).map(\.id))
        case .tasks, .pages, .skills, .voice: []
        }
        return store.bots.filter { ids.contains($0.id) }
    }

    private func load() async {
        async let channels: Void = store.refreshChannels()
        async let routines: Void = store.refreshRoutines()
        async let meetings: Void = store.meetings.loadSetup()
        let api = store.api
        let found = await withTaskGroup(of: String?.self) { group in
            for id in store.bots.map(\.id) { group.addTask { (try? await api.chief(id).on) == true ? id : nil } }
            var ids: Set<String> = []
            for await id in group { if let id { ids.insert(id) } }
            return ids
        }
        _ = await (channels, routines, meetings)
        if !Task.isCancelled { chiefs = found }
    }

    private func open(_ f: AppFeature) {
        switch f {
        case .chief:
            guard let bot = bots(.chief).first ?? app.selectedBot ?? store.bots.first else { return }
            app.openBotSettings(bot.id, .chief)
        case .routines: app.openLibrary(.routines)
        case .meetings: app.openSettings(.init(.meetings))
        case .tasks: app.openLibrary(.tasks)
        case .pages: app.openLibrary(.pages)
        case .skills: app.openLibrary(.skills)
        case .voice: app.openSettings(.init(.voice))
        case .channels: app.openSettings(.init(.channels))
        case .computer: app.openSettings(.init(.thisMac))
        }
    }
}

// MARK: - What does not work

extension AcornStore {
    /// The pages of Settings where something the user set up does not work. Their
    /// rows have a dot in the list; the page itself says what it is.
    var troubledPages: Set<SettingsSection> {
        guard maySetUp else { return [] }
        var pages: Set<SettingsSection> = []
        if [AccessGroup.mail, .calendars, .services, .apple].contains(where: { $0.items(self).contains { state(of: $0).level == .broken && !bots(with: $0).isEmpty } }) { pages.insert(.connections) }
        if has(.channels), channels.contains(where: { $0.enabled && [.error, .needsSignIn].contains($0.status.state) }) { pages.insert(.channels) }
        if let disk, disk.level != .ok { pages.insert(.storage) }
        if backups?.offsite?.needsAttention == true { pages.insert(.backup) }
        return pages
    }

    func loadTroubles() async {
        guard maySetUp else { return }
        async let access: Void = refreshAccess()
        async let channels: Void = refreshChannels()
        async let backups: Void? = try? refreshBackups()
        _ = await (access, channels, backups)
    }
}
