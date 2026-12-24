import SwiftUI

/// Settings › Approvals › Safety check: a second, small model that looks at
/// risky actions, so that bots can work while nobody watches.
struct SafetySettingsGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var settings: SafetySettings?
    @State private var error: AcornError?
    @State private var showsPicker = false
    /// A server from before this setting.
    @State private var missing = false

    var body: some View {
        if !missing {
            SettingsGroup("Safety check", footer: "The check never sees the text a bot has read from others, only where it came from, and it never sees secret values. Your rules always come first. Sending mail and messages, and deleting a bot, always wait for you.") {
                if let settings {
                    SettingsRow(icon: "checkmark.shield", iconTint: AcornColor.moss, title: "A second model looks at risky actions", subtitle: Self.detail(settings.review)) {
                        PopUpPicker("Safety check", selection: Binding(get: { settings.review }, set: { v in change { $0.review = v } })) {
                            Text("Decides").tag(ReviewMode.decide)
                            Text("Only advises").tag(ReviewMode.suggest)
                            Text("Off").tag(ReviewMode.off)
                        }
                        .labelsHidden().fixedSize()
                        .accessibilityLabel("What the safety check may do")
                        .accessibilityIdentifier("safety.review")
                    }
                    RowDivider(inset: 52)
                    SettingsRow(icon: "person.2", iconTint: AcornColor.amber, title: "Be strict after text from others",
                                subtitle: settings.review == .off ? "After a page, a mail or a ticket, risky actions ask you." : "After a page, a mail or a ticket, risky actions are always checked.") {
                        Toggle("Be strict after text from others", isOn: Binding(get: { settings.strict }, set: { v in change { $0.strict = v } }))
                            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                            .accessibilityIdentifier("safety.strict")
                    }
                    if settings.review != .off {
                        RowDivider(inset: 52)
                        SettingsRow(icon: "cpu", iconTint: AcornColor.plum, title: "Model of the check",
                                    subtitle: settings.brain == nil ? "A small, fast one from the bot's own provider." : "The same one for all bots.") {
                            HStack(spacing: 6) {
                                if settings.brain != nil {
                                    Button { change { $0.brain = nil } } label: { Image(systemName: "arrow.uturn.backward") }
                                        .buttonStyle(.acornIcon()).help("Use a small model of the bot's own provider")
                                        .accessibilityLabel("Use a small model of the bot's own provider")
                                }
                                Button { showsPicker = true } label: {
                                    if let brain = settings.brain { BrainChipLabel(brain: brain) } else { AutomaticBrainLabel() }
                                }
                                .buttonStyle(.plain)
                                .disabled(settings.brain == nil && store.bots.isEmpty)
                                .accessibilityLabel(settings.brain == nil ? "Model: automatic" : "Model")
                                .popover(isPresented: $showsPicker) {
                                    if let current = settings.brain ?? store.bots.first?.brain {
                                        BrainPicker(current: current, switchNote: "A small, fast model is best: a bot waits for each check.") { b in change { $0.brain = b } }
                                            .presentationCompactAdaptation(.sheet)
                                    }
                                }
                            }
                        }
                    }
                } else if error == nil {
                    SkeletonRows(count: 2, avatar: false)
                }
                if let error { ErrorMessageView(error) { Task { await load() } }.padding(12) }
            }
            .animation(Motion.gentle(Motion.standard), value: settings)
            .task { await load() }
        }
    }

    private static func detail(_ mode: ReviewMode) -> String {
        switch mode {
        case .decide: return "It allows, stops, or asks you when it is not sure."
        case .suggest: return "You decide. Its opinion stands on the card."
        case .off: return "Only your rules and each bot's setting count."
        }
    }

    private func load() async {
        error = nil
        do { settings = try await store.api.safetySettings() } catch {
            let e = AcornError.from(error)
            if e.status == 404 { missing = true } else { self.error = e }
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
                SettingsRow(icon: "list.bullet.clipboard", iconTint: AcornColor.sky, title: "Decided without you",
                            subtitle: "What \(store.bot(botId)?.name ?? "your bots") did or could not do, and why. Make a rule from any line.") {
                    RowChevron()
                }
            }
            .buttonStyle(.acornRow)
            .accessibilityIdentifier("safety.decisions")
        }
        .sheet(isPresented: $shows) { DecisionsSheet(botId: botId) }
    }
}
