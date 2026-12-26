import SwiftUI

/// The fallback of one bot, in its Brain settings: the server's, none, or its own.
struct BotFallbackGroup: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?

    private var mode: FallbackMode { bot.fallback?.mode ?? .default }

    var body: some View {
        if let settings = store.turnSettings {
            VStack(alignment: .leading, spacing: 8) {
                SettingsGroup(String(localized: "When this brain can’t work"), footer: String(localized: "Out of quota, signed out or down: \(bot.name) goes on with the fallback, says so in the chat, and goes back later. \(FallbackWords.cost)")) {
                    FallbackRow(brain: store.fallbackBrain(for: bot), word: word(settings), picks: bot.fallback?.brain ?? settings.fallback) { choose in
                        Button { save(.init(mode: .default)) } label: { CheckedLabel(settings.fallback.map { String(localized: "Default (\(store.brainName($0)))") } ?? String(localized: "Default (none)"), isOn: mode == .default) }
                        Button { save(.init(mode: .off)) } label: { CheckedLabel(String(localized: "None (brain)", defaultValue: "None"), isOn: mode == .off) }
                        Divider()
                        Button("Choose a Brain…", action: choose)
                    } onPick: { save(.own($0)) }
                    BotOwnNote(what: .fallback, bot: bot)
                }
                if let error { ErrorMessageView(error) }
            }
        }
    }

    private func word(_ settings: TurnSettings) -> String {
        switch mode {
        case .off: String(localized: "None (brain)", defaultValue: "None")
        case .default: settings.fallback == nil ? String(localized: "None (brain)", defaultValue: "None") : String(localized: "Default")
        case .own: ""
        }
    }

    private func save(_ fallback: BrainFallback) {
        error = nil
        Task { do { try await store.updateBot(bot.id, BotPatch(fallback: fallback)) } catch { self.error = AcornError.from(error) } }
    }
}

/// The fallback of all bots without their own, and what happens at a reset.
struct TurnSettingsGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?

    var body: some View {
        if let settings = store.turnSettings {
            VStack(alignment: .leading, spacing: 8) {
                SettingsGroup(String(localized: "When a brain can’t work"), footer: String(localized: "A bot whose brain is out of quota, signed out or down goes on with the fallback and says so in its chat. Each bot can have its own in its Brain settings. \(FallbackWords.cost)")) {
                    FallbackRow(brain: settings.fallback, word: settings.fallback == nil ? String(localized: "None (brain)", defaultValue: "None") : "", picks: settings.fallback) { choose in
                        Button { save { $0.fallback = nil } } label: { CheckedLabel(String(localized: "None (brain)", defaultValue: "None"), isOn: settings.fallback == nil) }
                        Divider()
                        Button("Choose a Brain…", action: choose)
                    } onPick: { brain in save { $0.fallback = brain } }
                    RowDivider(inset: 12)
                    Toggle(isOn: Binding(get: { settings.autoResume }, set: { on in save { $0.autoResume = on } })) {
                        VStack(alignment: .leading, spacing: 1) {
                            Text("Go on when a limit resets").font(.acornBody).foregroundStyle(AcornColor.ink)
                            Text("Work a limit stopped continues by itself").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .toggleStyle(.switch).tint(AcornColor.moss)
                    .padding(.horizontal, 12).padding(.vertical, 10)
                    .spokenAsOneSwitch()
                    .accessibilityIdentifier("turns.autoResume")
                }
                if let error { ErrorMessageView(error) }
            }
        }
    }

    private func save(_ change: (inout TurnSettings) -> Void) {
        guard var next = store.turnSettings else { return }
        change(&next)
        error = nil
        Task { do { try await store.saveTurnSettings(next) } catch { self.error = AcornError.from(error) } }
    }
}

enum FallbackWords {
    static let cost = String(localized: "A brain with an API key is paid per use.")
}

/// A row with the chosen fallback and a menu to change it.
private struct FallbackRow<Items: View>: View {
    /// The brain that takes over now, and a word before it ("Default", "None").
    var brain: Brain?
    var word: String
    /// What the picker starts on.
    var picks: Brain?
    @ViewBuilder var items: (@escaping () -> Void) -> Items
    var onPick: (Brain) -> Void
    @Environment(AcornStore.self) private var store
    @State private var picking = false

    var body: some View {
        HStack(spacing: 12) {
            VStack(alignment: .leading, spacing: 1) {
                Text("Fallback brain").font(.acornBody).foregroundStyle(AcornColor.ink)
                if let brain, !store.isReady(brain) {
                    Text("Not set up any more. Choose another one.").font(.acornCaption).foregroundStyle(AcornColor.amber)
                } else if brain?.kind == .api {
                    Text("Paid per use").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
            }
            Spacer(minLength: 8)
            Menu { items { picking = true } } label: {
                HStack(spacing: 6) {
                    if !word.isEmpty { Text(word).foregroundStyle(brain == nil ? AcornColor.ink : AcornColor.inkSecondary) }
                    if let brain {
                        BrainSourceIcon(brain: brain, size: 16)
                        Text(store.brainName(brain)).foregroundStyle(AcornColor.ink).lineLimit(1)
                    }
                    PopUpChevron()
                }
                .font(.acornCallout)
                .contentShape(Rectangle())
            }
            .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden)
            .accessibilityLabel("\(String(localized: "Fallback brain")): \([word, brain.map(store.brainName) ?? ""].filter { !$0.isEmpty }.joined(separator: ", "))")
            .accessibilityIdentifier("fallback.menu")
            .popover(isPresented: $picking) {
                BrainPicker(current: picks ?? Brain(kind: .unknown), switchNote: String(localized: "Used only while the bot’s own brain can’t work.")) { onPick($0) }
                    .presentationCompactAdaptation(.sheet)
                    .acornPartSheet()
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
    }
}

extension AcornStore {
    /// "Claude Haiku", "OpenRouter GLM 5".
    func brainName(_ brain: Brain) -> String {
        [sourceName(for: brain), modelName(for: brain)].compactMap { $0 }.joined(separator: " ")
    }
}

/// Says that another brain stands in, where the bot's brain is shown.
struct StandInNote: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store

    var body: some View {
        if let now = bot.fallbackNow {
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Image(systemName: "arrow.triangle.swap").foregroundStyle(AcornColor.amber).accessibilityHidden(true)
                Text(Self.words(now, bot: bot, store: store)).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .font(.acornCaption)
        }
    }

    static func words(_ now: FallbackNow, bot: Bot, store: AcornStore) -> String {
        if now.cause == .spending { return String(localized: "\(store.brainName(now.brain)) stands in: the spending limit is reached.") }
        let source = store.sourceName(for: bot.brain), brain = store.brainName(now.brain)
        let why = switch now.cause {
        case .limit: String(localized: "\(source) has reached its limit.")
        case .signedOut: String(localized: "\(source) is signed out.")
        case .key: String(localized: "\(source) has no working key.")
        case .notInstalled: String(localized: "\(source) is not installed.")
        default: String(localized: "\(source) is not answering.")
        }
        if let until = now.until, until > Date() { return String(localized: "\(brain) stands in \(LimitTime.until(until)): \(why)") }
        return String(localized: "\(brain) stands in: \(why)")
    }
}
