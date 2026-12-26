import SwiftUI

/// Settings › Approvals › Safety check: a second, small model that looks at
/// risky actions, so that bots can work while nobody watches.
struct SafetySettingsGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var settings: SafetySettings?
    @State private var error: AcornError?

    var body: some View {
        SettingsGroup(String(localized: "Safety check"), footer: String(localized: "The check never sees the text a bot has read from others, only where it came from, and it never sees secret values. Your rules always come first. Sending mail and messages, and deleting a bot, always wait for you.")) {
            if let settings {
                SettingsRow(icon: "checkmark.shield", iconTint: AcornColor.moss, title: String(localized: "A second model looks at risky actions"), subtitle: Self.detail(settings.review)) {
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
                SettingsRow(icon: "person.2", iconTint: AcornColor.amber, title: String(localized: "Be strict after text from others"),
                            subtitle: settings.review == .off ? String(localized: "After a page, a mail or a ticket, risky actions ask you.") : String(localized: "After a page, a mail or a ticket, risky actions are always checked.")) {
                    Toggle("Be strict after text from others", isOn: Binding(get: { settings.strict }, set: { v in change { $0.strict = v } }))
                        .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                        .accessibilityIdentifier("safety.strict")
                }
                if settings.review != .off {
                    RowDivider(inset: 52)
                    SettingsRow(icon: "cpu", iconTint: AcornColor.plum, title: String(localized: "Model of the check"),
                                subtitle: settings.brain == nil ? String(localized: "A small, fast one from the bot's own provider.") : String(localized: "The same one for all bots.")) {
                        OptionalBrainPicker(brain: Binding(get: { settings.brain }, set: { b in change { $0.brain = b } }), start: store.bots.first?.brain,
                                            automatic: String(localized: "Automatic"), reset: String(localized: "Use a small model of the bot's own provider"),
                                            switchNote: String(localized: "A small, fast model is best: a bot waits for each check."))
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
        case .decide: return String(localized: "It allows, stops, or asks you when it is not sure.")
        case .suggest: return String(localized: "You decide. Its opinion stands on the card.")
        case .off: return String(localized: "Only your rules and each bot's setting count.")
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
                SettingsRow(icon: "list.bullet.clipboard", iconTint: AcornColor.sky, title: String(localized: "Decided without you"),
                            subtitle: String(localized: "What \(store.bot(botId)?.name ?? String(localized: "your bots")) did or could not do, and why. Make a rule from any line.")) {
                    RowChevron()
                }
            }
            .buttonStyle(.acornRow)
            .accessibilityIdentifier("safety.decisions")
        }
        .sheet(isPresented: $shows) { DecisionsSheet(botId: botId) }
    }
}
