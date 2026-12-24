import SwiftUI

// Turning a part of Acorn off: the switch, and what stands where the part was.

extension Feature {
    /// Name, words, picture and tint are the ones of the overview.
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

    /// Nil for a feature without a page in the Library.
    var page: SidebarItem? {
        switch self {
        case .routines: .routines
        case .meetings: .meetings
        case .tasks: .tasks
        case .pages: .pages
        case .skills: .skills
        case .voice, .channels: nil
        }
    }

    /// What is gone while it is off.
    var whenOff: String {
        switch self {
        case .routines: "No routine runs, and bots cannot make one. The Chief of Staff keeps its own."
        case .meetings: "No bot joins a call, and Acorn records nothing."
        case .tasks: "Bots do one thing after the other, in the chat."
        case .pages: "Bots make no pages or trackers. Cards in your chats still open the ones you have."
        case .skills: "Bots do not know the skills, and $ does nothing in a message."
        case .voice: "No calls, no dictation, and nothing is read aloud."
        case .channels: "Telegram and email to your bots rest. Messages wait until you turn it on."
        }
    }
}

extension SidebarItem {
    /// The feature a page belongs to. A page or a meeting that a chat links to
    /// opens also while its feature is off.
    var feature: Feature? { Feature.allCases.first { $0.page == self } }
}

extension AcornStore {
    func shows(_ item: SidebarItem) -> Bool { item.feature.map(has) ?? true }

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
            if store.featuresSupported {
                SettingsGroup(footer: on ? nil : feature.whenOff + " Nothing was deleted.") {
                    SettingsRow(icon: feature.shown.symbol, iconTint: on ? feature.shown.tint : AcornColor.inkTertiary, title: feature.shown.title,
                                subtitle: on ? "On for all devices and bots" : "Off for all devices and bots") {
                        FeatureSwitch(feature: feature)
                    }
                }
            }
            if on { content.transition(.reveal) }
        }
        .animation(Motion.gentle(Motion.standard), value: on)
    }
}

/// The page of a feature that is off: a link or a shortcut can still lead here.
struct FeatureGate<Content: View>: View {
    var item: SidebarItem
    @ViewBuilder var content: Content
    @Environment(AcornStore.self) private var store

    var body: some View {
        if let f = item.feature, !store.has(f) {
            EmptyStateView(symbol: f.shown.symbol, title: "\(f.shown.title) \(f.shown.isPlural ? "are" : "is") off", message: f.whenOff + " Nothing was deleted.") {
                Button("Turn On") { Task { do { try await store.setFeature(f, on: true) } catch { store.report(error) } } }
                    .buttonStyle(.acornPrimary(small: true))
                    .accessibilityIdentifier("feature.on")
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(AcornColor.canvas)
        } else {
            content.onAppear { if let f = item.feature { UsageNumbers.shared.used(f) } }
        }
    }
}
