import SwiftUI

/// Create or edit a routine and its triggers.
struct RoutineEditor: View {
    var routine: Routine?
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.undoHost) private var undoHost
    @Environment(\.dismiss) private var dismiss

    @State private var botId: String
    @State private var name: String
    @State private var prompt: String
    @State private var triggers: [TriggerDraft]
    @State private var notify: RoutineNotify
    @State private var enabled: Bool
    @State private var options: RoutineOptions
    /// The card of a bot's suggestion: "Add" answers it.
    private var suggestion: Item?
    /// It starts from a filled-in form: an example would replace it.
    private var copy: Bool
    @State private var saving = false
    @State private var error: AcornError?

    /// `prefill`: what the user typed after `/routine` in a thread; it
    /// becomes the prompt, and a schedule named in it is the start value.
    /// `draft`: a filled-in form for a new routine (a copy, an example).
    init(routine: Routine?, botId: String, prefill: String? = nil, draft: RoutineInput? = nil) {
        self.routine = routine
        copy = draft != nil
        let filled = routine?.input ?? draft
        let words = (prefill ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        _botId = State(initialValue: routine?.botId ?? botId)
        _name = State(initialValue: filled?.name ?? Self.name(from: words))
        _prompt = State(initialValue: filled?.prompt ?? words)
        _triggers = State(initialValue: filled.map { Self.triggers(of: $0).map(TriggerDraft.init) }
            ?? [TriggerDraft(type: .schedule, schedule: ScheduleDraft.guess(from: words) ?? .dailyAt(hour: 8, minute: 0))])
        _notify = State(initialValue: filled?.notify ?? .onFindings)
        _enabled = State(initialValue: routine?.enabled ?? true)
        _options = State(initialValue: filled?.options ?? RoutineOptions())
    }

    /// "Edit" on a routine a bot suggested.
    init(suggestion item: Item) {
        var input: RoutineInput?
        if case .routineSuggestion(let d) = item.payload { input = d.routine }
        self.init(routine: nil, botId: input?.botId ?? "", draft: input)
        suggestion = item
    }

    /// The triggers of a form; an older one has only a schedule.
    private static func triggers(of input: RoutineInput) -> [RoutineTrigger] {
        input.triggers ?? input.schedule.map { [RoutineTrigger(schedule: $0)] } ?? []
    }

    private func fill(_ example: RoutineExample) {
        Haptics.selection()
        withAnimation(Motion.standard) {
            name = example.name
            prompt = example.prompt
            triggers = [TriggerDraft(type: .schedule, schedule: example.schedule)]
            notify = example.notify
        }
    }

    /// "[your topic]" in an example that nobody filled in yet.
    static func hasBlanks(_ prompt: String) -> Bool {
        prompt.range(of: #"\[[a-z][^\]\n]{2,40}\](?!\()"#, options: .regularExpression) != nil
    }

    var body: some View {
        SheetScaffold(routine != nil ? String(localized: "Edit Routine") : suggestion != nil ? String(localized: "Suggested Routine") : String(localized: "New Routine"), size: CGSize(width: 560, height: 680),
                      confirm: SheetConfirm(routine == nil ? String(localized: "Add") : String(localized: "Save"),
                                            disabled: name.trimmingCharacters(in: .whitespaces).isEmpty || prompt.trimmingCharacters(in: .whitespaces).isEmpty || saving,
                                            action: save)) {
            Form {
                // On top: at the end of a long form nobody would see it.
                if let error { Section { ErrorMessageView(error) } }
                Section {
                    PopUpPicker(String(localized: "Bot"), selection: $botId) {
                        ForEach(store.bots) { Text($0.name).tag($0.id) }
                    }
                    .disabled(suggestion != nil)
                    TextField("Name", text: $name, prompt: Text("Morning briefing"))
                    FormTextArea(String(localized: "What should the bot do?"), text: $prompt, prompt: String(localized: "Check my calendar and inbox, and tell me what matters today."))
                    if routine == nil, !copy { RoutineExampleMenu(choose: fill) }
                } footer: {
                    if Self.hasBlanks(prompt) { Text("Replace the parts in [brackets] with your own words.") }
                }
                ForEach($triggers) { $draft in
                    Section {
                        TriggerFields(draft: $draft, botId: botId)
                    } header: {
                        HStack(spacing: 6) {
                            Label(draft.title, systemImage: draft.symbol)
                            Spacer()
                            Button {
                                withAnimation(Motion.standard) { triggers.removeAll { $0.id == draft.id } }
                            } label: {
                                Image(systemName: "minus.circle")
                            }
                            .buttonStyle(.borderless)
                            .help("Remove trigger")
                            .accessibilityLabel("Remove \(draft.title.insideSentence) trigger")
                        }
                    }
                }
                Section {
                    AddTriggerMenu { draft in
                        withAnimation(Motion.standard) { triggers.append(draft) }
                    }
                    .disabled(triggers.count >= 10)
                } footer: {
                    if triggers.isEmpty {
                        Text("Without a trigger, the routine runs only when you start it.")
                    }
                }
                Section {
                    PopUpPicker(String(localized: "Tell me"), selection: $notify) {
                        Text("Every time").tag(RoutineNotify.always)
                        Text("Only when there's news").tag(RoutineNotify.onFindings)
                        Text("Never").tag(RoutineNotify.never)
                    }
                    Toggle("Enabled", isOn: $enabled).tint(AcornColor.moss)
                }
                RoutineOptionFields(options: $options, botId: botId, scheduled: triggers.contains { $0.type == .schedule }, runCount: routine?.runCount ?? 0)
                if let routine {
                    Section {
                        Button("Delete Routine", role: .destructive) {
                            Task {
                                do { try await app.delete(.routine(routine), host: undoHost); dismiss() } catch { self.error = AcornError.from(error) }
                            }
                        }
                        .tint(AcornColor.rust)
                    }
                }
            }
            .formStyle(.grouped)
        }
    }

    /// A short name from the first words: "Check my inbox every morning" → "Check my inbox".
    static func name(from words: String) -> String {
        guard !words.isEmpty else { return "" }
        let stop: Set<String> = ["every", "each", "daily", "at", "on", "weekdays", "hourly"]
        let kept = words.split(separator: " ").prefix { !stop.contains($0.lowercased()) }.prefix(5).joined(separator: " ")
        let name = kept.isEmpty ? String(words.prefix(40)) : kept
        return name.prefix(1).uppercased() + name.dropFirst()
    }

    func save() {
        let list: [RoutineTrigger]
        do { list = try triggers.map { try $0.trigger() } } catch {
            self.error = AcornError.from(error)
            return
        }
        saving = true
        var input = RoutineInput(botId: botId, name: name.trimmingCharacters(in: .whitespaces), prompt: prompt, triggers: list, enabled: enabled, notify: notify)
        input.options = options
        Task {
            do {
                if let suggestion { try await store.addSuggestion(suggestion, input) } else { try await store.saveRoutine(id: routine?.id, input) }
                Haptics.success()
                dismiss()
            } catch {
                self.error = AcornError.from(error)
            }
            saving = false
        }
    }
}
