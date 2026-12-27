import SwiftUI

// Turning a part of Acorn off: the switch, and what stands where the part was.

extension Feature {
    /// Name, words, picture and tint are the ones of Settings › Features.
    var shown: AppFeature {
        switch self {
        case .routines: .routines
        case .meetings: .meetings
        case .tasks: .tasks
        case .pages: .pages
        case .skills: .skills
        case .voice: .voice
        case .channels: .channels
        }
    }

    /// What is gone while it is off.
    var whenOff: String {
        switch self {
        case .routines: String(localized: "Routines are paused and bots can’t create new ones. Chief of Staff keeps running.")
        case .meetings: String(localized: "Bots won’t join calls and recording is disabled.")
        case .tasks: String(localized: "Bots handle one request at a time in chat.")
        case .pages: String(localized: "Bots can’t create pages. Existing pages stay accessible from chat.")
        case .skills: String(localized: "Skills are hidden from bots and $ shortcuts are disabled.")
        case .voice: String(localized: "Calls, dictation, and read aloud are disabled.")
        case .channels: String(localized: "Telegram, Slack, and email channels are paused until re-enabled.")
        }
    }
}

extension AcornStore {
    func shows(_ page: LibraryPage) -> Bool { page.feature.map(has) ?? maySetUp }

    func shows(_ section: BotSettingsSection) -> Bool { section != .routines || has(.routines) }
}

/// The switch of a feature, for all devices and bots.
struct FeatureSwitch: View {
    var feature: Feature
    @Environment(AcornStore.self) private var store

    var body: some View {
        Toggle(feature.shown.title, isOn: Binding(get: { store.has(feature) }, set: { on in
            Task { do { try await store.setFeature(feature, on: on) } catch { store.report(error); Haptics.error() } }
        }))
        .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
        .accessibilityIdentifier("feature.\(feature.rawValue)")
    }
}

/// The settings page of a feature: its switch on top, and the rest only while it is on.
struct FeatureSettings<Content: View>: View {
    var feature: Feature
    @ViewBuilder var content: Content
    @Environment(AcornStore.self) private var store

    var body: some View {
        let on = store.has(feature)
        VStack(alignment: .leading, spacing: 22) {
            SettingsGroup(footer: on ? nil : feature.whenOff + " " + String(localized: "Nothing was deleted.")) {
                SettingsRow(title: feature.shown.title) {
                    FeatureSwitch(feature: feature)
                }
            }
            if on { content.transition(.reveal) }
        }
        .animation(Motion.standard, value: on)
    }
}

/// The page of a feature that is off: a link or a shortcut can still lead
/// here. One page or one meeting that a chat links to opens without this gate.
struct FeatureGate<Content: View>: View {
    var page: LibraryPage
    @ViewBuilder var content: Content
    @Environment(AcornStore.self) private var store

    var body: some View {
        if let f = page.feature, !store.has(f) {
            EmptyStateView(symbol: f.shown.symbol, title: f.shown.isPlural ? String(localized: "\(f.shown.title) are off") : String(localized: "\(f.shown.title) is off"), message: f.whenOff + " " + String(localized: "Nothing was deleted.")) {
                Button("Turn On") { Task { do { try await store.setFeature(f, on: true) } catch { store.report(error) } } }
                    .buttonStyle(.acornPrimary(small: true))
                    .accessibilityIdentifier("feature.on")
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(AcornColor.canvas)
        } else {
            content.onAppear { if let f = page.feature { UsageNumbers.shared.used(f) } }
        }
    }
}
