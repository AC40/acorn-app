import SwiftUI

/// All routines, grouped by bot (or one bot's routines).
public struct RoutinesView: View {
    var botId: String?
    @Environment(AcornStore.self) private var store
    @State private var editing: RoutineEditorRequest?
    @State private var showing: RoutineRef?

    struct RoutineRef: Identifiable { var id: String }

    public init(botId: String? = nil) { self.botId = botId }

    struct RoutineEditorRequest: Identifiable {
        var routine: Routine?
        var botId: String?
        /// A filled-in form for a new routine: a copy or an example.
        var draft: RoutineInput?
        var id: String { routine?.id ?? "new-\(botId ?? "")-\(draft?.name ?? "")" }
    }

    public var body: some View {
        let list = (botId.map { store.routines(for: $0) } ?? store.routines).sorted { ($0.nextRunAt ?? .distantFuture) < ($1.nextRunAt ?? .distantFuture) }
        ScrollView {
            VStack(alignment: .leading, spacing: PageMetrics.spacing) {
                if botId == nil {
                    PageHeader("Routines", "Bots wake up on a schedule or when something happens, like new mail, and tell you when there's something worth knowing.") {
                        if !store.bots.isEmpty {
                            Button { editing = RoutineEditorRequest(routine: nil, botId: store.bots.first?.id) } label: { Label("New Routine", systemImage: "plus") }
                                .buttonStyle(.acornPrimary(small: true))
                                .keyboardShortcut("n", modifiers: [.command, .shift])
                        }
                    }
                }
                if store.bots.isEmpty, store.hasLoaded {
                    FirstBotState(symbol: "clock.arrow.circlepath", message: "A routine is work that a bot does by itself, so it needs a bot.")
                } else if list.isEmpty {
                    EmptyStateView(symbol: "clock.arrow.circlepath", title: "No routines yet",
                                   message: "Ask a bot to \"check my inbox every morning\", add your own, or start from an example.") {
                        if botId != nil {
                            Button("New Routine") { editing = RoutineEditorRequest(routine: nil, botId: botId) }.buttonStyle(.acornPrimary(small: true))
                        }
                    }
                    .frame(maxWidth: .infinity)
                    if let first = botId ?? store.bots.first?.id {
                        RoutineExampleList { editing = RoutineEditorRequest(botId: first, draft: $0.input(botId: first)) }
                    }
                } else {
                    VStack(spacing: 0) {
                        ForEach(Array(list.enumerated()), id: \.element.id) { idx, routine in
                            if idx > 0 { RowDivider(inset: 56) }
                            RoutineRow(routine: routine, showsBot: botId == nil,
                                       onOpen: { showing = RoutineRef(id: routine.id) },
                                       onEdit: { editing = RoutineEditorRequest(routine: routine, botId: routine.botId) },
                                       onDuplicate: { editing = RoutineEditorRequest(botId: routine.botId, draft: routine.copy()) })
                        }
                    }
                    .acornSurface()
                    if botId != nil {
                        Button { editing = RoutineEditorRequest(routine: nil, botId: botId) } label: { Label("New Routine", systemImage: "plus") }
                            .buttonStyle(.acornSecondary(small: true))
                    }
                }
            }
            .padding(.horizontal, botId == nil ? PageMetrics.horizontal : 0)
            .padding(.vertical, botId == nil ? PageMetrics.vertical : 0)
            .frame(maxWidth: 760)
            .frame(maxWidth: .infinity, alignment: Alignment(horizontal: PageMetrics.side, vertical: .center))
        }
        .scrollDisabled(botId != nil)
        .background(botId == nil ? AcornColor.canvas : .clear)
        .refreshable { await store.refreshRoutines() }
        .task { await store.refreshRoutines() }
        .sheet(item: $editing) { req in
            RoutineEditor(routine: req.routine, botId: req.botId ?? store.bots.first?.id ?? "", draft: req.draft)
        }
        .sheet(item: $showing) { ref in
            RoutineDetail(routineId: ref.id)
        }
        .navigationTitle("Routines")
        #if os(iOS)
        .toolbar {
            if botId == nil {
                ToolbarItem(placement: .primaryAction) {
                    Button { editing = RoutineEditorRequest(routine: nil, botId: store.bots.first?.id) } label: { Label("New Routine", systemImage: "plus") }
                        .disabled(store.bots.isEmpty)
                }
            }
        }
        #endif
    }
}

struct RoutineRow: View {
    var routine: Routine
    var showsBot: Bool
    var onOpen: () -> Void
    var onEdit: () -> Void
    var onDuplicate: () -> Void
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.undoHost) private var undoHost
    @State private var running = false
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        // Very large text needs the whole width: the switch goes below it.
        let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 10)) : AnyLayout(HStackLayout(spacing: 12))
        layout {
            HStack(spacing: 12) { about; Spacer(minLength: 0) }
            HStack(spacing: 12) { controls }
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
        .opens(onOpen)
        .contextMenu {
            Button("Open", systemImage: "list.bullet.rectangle", action: onOpen)
            Button("Run Now", systemImage: "play") { Task { do { try await store.runRoutine(routine.id) } catch { store.report(error) } } }
                .disabled(routine.running)
            if routine.pausedText != nil {
                Button("Resume", systemImage: "play") { Task { do { try await store.resume(routine) } catch { store.report(error) } } }
            }
            Divider()
            Button("Edit…", systemImage: "pencil", action: onEdit)
            Button("Duplicate…", systemImage: "plus.square.on.square", action: onDuplicate)
            Divider()
            Button("Delete", systemImage: "trash", role: .destructive) { Task { do { try await app.delete(.routine(routine), host: undoHost) } catch { store.report(error) } } }
        }
    }

    @ViewBuilder private var about: some View {
            if showsBot, let bot = store.bot(routine.botId) {
                BlobView(avatar: bot.avatar, animated: false).frame(width: 32, height: 32)
            } else {
                SymbolTile("clock.arrow.circlepath", tint: AcornColor.sky, size: 32)
            }
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(routine.name).font(.acornBody.weight(.semibold)).foregroundStyle(routine.enabled ? AcornColor.ink : AcornColor.inkTertiary)
                        .roomyLines(1)
                    if routine.createdBy == .bot {
                        MadeByBotMark()
                    }
                    if routine.needsAttention {
                        Image(systemName: "exclamationmark.triangle.fill").font(.system(size: 10)).foregroundStyle(AcornColor.rust)
                            .accessibilityLabel(routine.lastStatus == .error ? "Last run failed" : "A trigger has a problem")
                    }
                }
                Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).roomyLines(2)
                RoutineStateLine(routine: routine)
            }
            .readsAsButton(onOpen)
    }

    @ViewBuilder private var controls: some View {
            Button {
                running = true
                Task {
                    do { try await store.runRoutine(routine.id); Haptics.success() } catch { store.report(error) }
                    running = false
                }
            } label: {
                if running || routine.running { ProgressView().controlSize(.small) } else { Image(systemName: "play.fill") }
            }
            .buttonStyle(.acornIcon())
            .disabled(routine.running)
            .help(routine.running ? "Running" : "Run now")
            .accessibilityLabel("Run \(routine.name) now")
            Toggle(routine.name, isOn: Binding(get: { routine.enabled }, set: { v in Task { await store.setRoutineEnabled(routine, v) } }))
                .labelsHidden()
                .toggleStyle(.switch)
                .controlSize(.small)
                .tint(AcornColor.moss)
                .accessibilityLabel("\(routine.name) enabled")
    }

    var detail: String {
        var parts = [routine.scheduleText]
        if routine.running { parts.append(routine.options.beside ? "works beside the chat" : "running") }
        else if routine.enabled, let next = routine.nextRunAt { parts.append(RoutineTiming.next(next)) }
        else if !routine.enabled { parts.append(routine.endedText?.lowercasedFirst ?? "off") }
        if routine.createdBy == .chief { parts.append("by the chief of staff") }
        return parts.joined(separator: " · ")
    }
}

extension Routine {
    /// The last run failed, or a trigger paused itself or failed its last check.
    var needsAttention: Bool {
        lastStatus == .error || triggers.contains { $0.state?.pausedReason != nil || $0.state?.lastError != nil }
    }
}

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
        withAnimation(Motion.gentle(Motion.standard)) {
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
        SheetScaffold(routine != nil ? "Edit Routine" : suggestion != nil ? "Suggested Routine" : "New Routine", size: CGSize(width: 560, height: 680),
                      confirm: SheetConfirm(routine == nil ? "Add" : "Save",
                                            disabled: name.trimmingCharacters(in: .whitespaces).isEmpty || prompt.trimmingCharacters(in: .whitespaces).isEmpty || saving,
                                            action: save)) {
            Form {
                // On top: at the end of a long form nobody would see it.
                if let error { Section { ErrorMessageView(error) } }
                Section {
                    PopUpPicker("Bot", selection: $botId) {
                        ForEach(store.bots) { Text($0.name).tag($0.id) }
                    }
                    .disabled(suggestion != nil)
                    TextField("Name", text: $name, prompt: Text("Morning briefing"))
                    FormTextArea("What should the bot do?", text: $prompt, prompt: "Check my calendar and inbox, and tell me what matters today.")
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
                                withAnimation(Motion.gentle(Motion.standard)) { triggers.removeAll { $0.id == draft.id } }
                            } label: {
                                Image(systemName: "minus.circle")
                            }
                            .buttonStyle(.borderless)
                            .help("Remove trigger")
                            .accessibilityLabel("Remove \(draft.title.lowercased()) trigger")
                        }
                    }
                }
                Section {
                    AddTriggerMenu { draft in
                        withAnimation(Motion.gentle(Motion.standard)) { triggers.append(draft) }
                    }
                    .disabled(triggers.count >= 10)
                } footer: {
                    if triggers.isEmpty {
                        Text("Without a trigger, the routine runs only when you start it.")
                    }
                }
                Section {
                    PopUpPicker("Tell me", selection: $notify) {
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

/// Every N hours / daily at / weekdays / custom cron, with a live preview.
struct ScheduleBuilder: View {
    @Binding var draft: ScheduleDraft

    var body: some View {
        PopUpPicker("Repeat", selection: Binding(get: { draft.mode }, set: { setMode($0) })) {
            ForEach(ScheduleDraft.Mode.allCases) { Text($0.title).tag($0) }
        }
        switch draft {
        case .everyHours(let h):
            Stepper(value: Binding(get: { h }, set: { draft = .everyHours(max(1, min(24, $0))) }), in: 1...24) {
                Text(h == 1 ? "Every hour" : "Every \(h) hours")
            }
        case .everyMinutes(let m):
            Stepper(value: Binding(get: { m }, set: { draft = .everyMinutes(max(5, $0)) }), in: 5...720, step: 5) {
                Text("Every \(m) minutes")
            }
        case .dailyAt(let h, let m):
            DatePicker("At", selection: timeBinding(h, m) { draft = .dailyAt(hour: $0, minute: $1) }, displayedComponents: .hourAndMinute)
        case .weekly(let days, let h, let m):
            WeekdayPicker(days: Binding(get: { days }, set: { draft = .weekly(days: $0, hour: h, minute: m) }))
            DatePicker("At", selection: timeBinding(h, m) { draft = .weekly(days: days, hour: $0, minute: $1) }, displayedComponents: .hourAndMinute)
        case .custom(let cron):
            TextField("Cron", text: Binding(get: { cron }, set: { draft = .custom(cron: $0) }), prompt: Text("0 */4 * * *"))
                .font(.acornMono)
                .autocorrectionDisabled()
            Text("Minute, hour, day of month, month, day of week.").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
        case .once(let date):
            DatePicker("On", selection: Binding(get: { date }, set: { draft = .once($0) }), in: Date()...)
        }
        // An interval says everything in its own row; a time of day also needs the zone.
        if !draft.isInterval {
        HStack(spacing: 6) {
            Image(systemName: "calendar.badge.clock").foregroundStyle(AcornColor.accent)
            Text(draft.humanText).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
            Spacer()
            Text(TimeZone.current.localizedName(for: .shortGeneric, locale: .current) ?? "").font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
        }
        .accessibilityElement(children: .combine)
        }
    }

    func setMode(_ mode: ScheduleDraft.Mode) {
        switch mode {
        case .interval: draft = .everyHours(4)
        case .daily: draft = .dailyAt(hour: 8, minute: 0)
        case .weekly: draft = .weekly(days: [1, 2, 3, 4, 5], hour: 9, minute: 0)
        case .custom: draft = .custom(cron: (draft.schedule().cron) ?? "0 */4 * * *")
        case .once: draft = .once(Date().addingTimeInterval(3600))
        }
    }

    func timeBinding(_ h: Int, _ m: Int, set: @escaping (Int, Int) -> Void) -> Binding<Date> {
        Binding(get: {
            Calendar.current.date(bySettingHour: h, minute: m, second: 0, of: Date()) ?? Date()
        }, set: { d in
            let c = Calendar.current.dateComponents([.hour, .minute], from: d)
            set(c.hour ?? 0, c.minute ?? 0)
        })
    }
}

struct WeekdayPicker: View {
    @Binding var days: Set<Int>
    var body: some View {
        let symbols = Calendar.current.veryShortWeekdaySymbols // Sunday first
        HStack(spacing: 6) {
            ForEach(1...7, id: \.self) { d in
                let on = days.contains(d)
                Button {
                    if on { if days.count > 1 { days.remove(d) } } else { days.insert(d) }
                    Haptics.selection()
                } label: {
                    Text(symbols[d % 7])
                        .font(.acornCallout.weight(.semibold))
                        .frame(width: textScaled(30), height: textScaled(30))
                        .foregroundStyle(on ? AcornColor.onAccent : AcornColor.inkSecondary)
                        .background(on ? AcornColor.accent : AcornColor.control, in: Circle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Calendar.current.weekdaySymbols[d % 7])
                .accessibilityAddTraits(on ? .isSelected : [])
            }
        }
    }
}

enum RoutineTiming {
    /// "next in 3 hours", or "due now" when the server has not moved the time on yet.
    static func next(_ date: Date, now: Date = Date()) -> String {
        date.timeIntervalSince(now) < 30 ? "due now" : "next " + date.formatted(.relative(presentation: .named))
    }

    static func short(_ date: Date, now: Date = Date()) -> String {
        date.timeIntervalSince(now) < 30 ? "due" : date.formatted(.relative(presentation: .numeric, unitsStyle: .narrow))
    }
}

/// Padding for full-page library screens. On iOS the navigation bar shows the
/// large title, so pages skip their own display title and sit closer to it.
enum PageMetrics {
    #if os(iOS)
    static let horizontal: CGFloat = 16
    static let vertical: CGFloat = 8
    static let showsDisplayTitle = false
    /// Where a page stands in a wide window: on the iPad under its title,
    /// which the system puts at the leading edge.
    static let side: HorizontalAlignment = .leading
    #else
    static let horizontal: CGFloat = 24
    static let vertical: CGFloat = 24
    static let showsDisplayTitle = true
    static let side: HorizontalAlignment = .center
    #endif
    /// Between the header and the parts of a page.
    static let spacing: CGFloat = 20
}
