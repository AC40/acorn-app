import SwiftUI

/// Settings › Approvals › Safety check: a second, small model that looks at
/// risky actions, so that bots can work while nobody watches.
struct SafetySettingsGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var settings: SafetySettings?
    @State private var error: AcornError?

    var body: some View {
        SettingsGroup(String(localized: "Safety check"), footer: String(localized: "The review never sees untrusted content or secret values. Your rules take precedence. Sending email or messages and deleting bots always require your approval.")) {
            if let settings {
                SettingsRow(icon: "checkmark.shield", iconTint: AcornColor.moss, title: String(localized: "Review risky actions"), subtitle: Self.detail(settings.review)) {
                    PopUpPicker(String(localized: "Safety check"), selection: Binding(get: { settings.review }, set: { v in change { $0.review = v } })) {
                        Text("Decides").tag(ReviewMode.decide)
                        Text("Only advises").tag(ReviewMode.suggest)
                        Text("Off").tag(ReviewMode.off)
                    }
                    .labelsHidden().fixedSize()
                    .accessibilityLabel("What the safety check may do")
                    .accessibilityIdentifier("safety.review")
                }
                RowDivider(inset: 52)
                SettingsRow(icon: "person.2", iconTint: AcornColor.amber, title: String(localized: "Strict after untrusted content"),
                            subtitle: settings.review == .off ? String(localized: "Ask before risky actions after reading web pages, email, or tickets.") : String(localized: "Always review risky actions after reading web pages, email, or tickets.")) {
                    Toggle("Strict after untrusted content", isOn: Binding(get: { settings.strict }, set: { v in change { $0.strict = v } }))
                        .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                        .accessibilityIdentifier("safety.strict")
                }
                if settings.review != .off {
                    RowDivider(inset: 52)
                    SettingsRow(icon: "cpu", iconTint: AcornColor.plum, title: String(localized: "Review model"),
                                subtitle: settings.brain == nil ? String(localized: "Small, fast model from the bot’s provider.") : String(localized: "Same model for all bots.")) {
                        OptionalBrainPicker(brain: Binding(get: { settings.brain }, set: { b in change { $0.brain = b } }), start: store.bots.first?.brain,
                                            automatic: String(localized: "Automatic"), reset: String(localized: "Use a small model from the bot’s provider"),
                                            switchNote: String(localized: "Use a fast model. Bots wait for each check."))
                    }
                }
            } else if error == nil {
                SkeletonRows(count: 2, avatar: false)
            }
            if let error { ErrorMessageView(error) { Task { await load() } }.groupRow(vertical: 12) }
        }
        .animation(Motion.standard, value: settings)
        .task { await load() }
    }

    private static func detail(_ mode: ReviewMode) -> String {
        switch mode {
        case .decide: return String(localized: "Allows, blocks, or asks you when unsure.")
        case .suggest: return String(localized: "Shows a recommendation on each approval card.")
        case .off: return String(localized: "Uses only your rules and per-bot approval levels.")
        }
    }

    private func load() async {
        error = nil
        do { settings = try await store.api.safetySettings() } catch {
            self.error = AcornError.from(error)
        }
    }

    private func change(_ edit: (inout SafetySettings) -> Void) {
        guard var next = settings else { return }
        let before = settings
        edit(&next)
        guard next != before else { return }
        settings = next
        error = nil
        Task {
            do { settings = try await store.api.updateSafetySettings(next) } catch {
                settings = before
                self.error = AcornError.from(error)
            }
        }
    }
}

/// Leads to the list of what ran or was stopped without a person.
struct DecisionsRow: View {
    var botId: String?
    @Environment(AcornStore.self) private var store
    @State private var shows = false

    var body: some View {
        SettingsGroup {
            Button { shows = true } label: {
                SettingsRow(icon: "list.bullet.clipboard", iconTint: AcornColor.sky, title: String(localized: "Automatic decisions"),
                            subtitle: String(localized: "Actions allowed or blocked automatically, and why.")) {
                    RowChevron()
                }
            }
            .buttonStyle(.acornRow)
            .accessibilityIdentifier("safety.decisions")
        }
        .sheet(isPresented: $shows) { DecisionsSheet(botId: botId) }
    }
}
