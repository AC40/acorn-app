import SwiftUI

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
        case .fallback: SettingsTarget(.agents, group: String(localized: "Fallback"))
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
