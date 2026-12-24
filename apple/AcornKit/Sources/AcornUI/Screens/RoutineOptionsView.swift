import SwiftUI

// The parts of the routine screens for its options: how it runs, when it
// ends, what it missed, what it reported, and examples to start from.

// MARK: - Editor

/// "How it runs" and "End" in the routine editor.
struct RoutineOptionFields: View {
    @Binding var options: RoutineOptions
    var botId: String
    /// It has a schedule, so runs can be missed.
    var scheduled: Bool
    /// Runs so far, for "3 of 10 done".
    var runCount = 0
    @Environment(AcornStore.self) private var store
    @State private var showsPicker = false

    var body: some View {
        let bot = store.bot(botId)
        let otherSource = options.brain.map { b in bot.map { !b.sameSource(as: $0.brain) } ?? false } ?? false
        Section {
            LabeledContent("Model") {
                HStack(spacing: 8) {
                    if options.brain != nil {
                        Button { options.brain = nil } label: { Image(systemName: "arrow.uturn.backward") }
                            .buttonStyle(.borderless)
                            .help("Use the bot's model")
                            .accessibilityLabel("Use the bot's model")
                    }
                    Button { showsPicker = true } label: {
                        if let brain = options.brain {
                            BrainChipLabel(brain: brain)
                        } else {
                            Chip("Same as the bot", icon: "cpu")
                        }
                    }
                    .buttonStyle(.plain)
                    .disabled(bot == nil)
                    .accessibilityLabel(options.brain == nil ? "Model: same as the bot" : "Model")
                    .popover(isPresented: $showsPicker) {
                        if let current = options.brain ?? bot?.brain {
                            BrainPicker(current: current, switchNote: "Another agent always runs beside the chat.") { options.brain = $0 }
                                .presentationCompactAdaptation(.sheet)
                        }
                    }
                }
            }
            Toggle("Run beside the chat", isOn: Binding(get: { options.beside || otherSource }, set: { options.beside = $0 }))
                .tint(AcornColor.moss)
                .disabled(otherSource)
            Toggle("Remember what it told you", isOn: $options.remember).tint(AcornColor.moss)
            if scheduled {
                PopUpPicker("When a run was missed", selection: $options.missed) {
                    Text("Run once, late").tag(MissedPolicy.runOnce)
                    Text("Skip it").tag(MissedPolicy.skip)
                    Text("Tell me").tag(MissedPolicy.tell)
                }
            }
        } header: {
            Text("How it runs")
        } footer: {
            Text(options.beside || otherSource
                 ? "Beside the chat, you can go on talking to the bot while the routine works. The result still comes into the chat."
                 : "While the routine works in the chat, your messages wait for it.")
        }
        Section("End") {
            Toggle("End on a date", isOn: Binding(get: { options.endsAt != nil }, set: { on in
                withAnimation(Motion.gentle(Motion.standard)) { options.endsAt = on ? Self.endOfDay(Date().addingTimeInterval(30 * 86_400)) : nil }
            }))
            .tint(AcornColor.moss)
            if let end = options.endsAt {
                DatePicker("Last day", selection: Binding(get: { end }, set: { options.endsAt = Self.endOfDay($0) }),
                           in: min(end, Date())..., displayedComponents: .date)
            }
            Toggle("End after a number of runs", isOn: Binding(get: { options.maxRuns > 0 }, set: { on in
                withAnimation(Motion.gentle(Motion.standard)) { options.maxRuns = on ? 10 : 0 }
            }))
            .tint(AcornColor.moss)
            if options.maxRuns > 0 {
                LabeledContent(runCount > 0 ? "Runs (\(runCount) done)" : "Runs") {
                    HStack(spacing: 6) {
                        TextField("Runs", value: Binding(get: { options.maxRuns }, set: { options.maxRuns = min(max($0, 1), 10_000) }), format: .number)
                            .labelsHidden()
                            .multilineTextAlignment(.trailing)
                            .frame(width: textScaled(64))
                            #if os(iOS)
                            .keyboardType(.numberPad)
                            #endif
                        Stepper("Runs", value: $options.maxRuns, in: 1...10_000).labelsHidden()
                    }
                }
            }
        }
    }

    /// "Last day" counts to its end.
    static func endOfDay(_ date: Date, calendar: Calendar = .current) -> Date {
        let start = calendar.startOfDay(for: date)
        return (calendar.date(byAdding: .day, value: 1, to: start) ?? date).addingTimeInterval(-1)
    }
}

/// The examples as rows: a tap opens the editor with one filled in.
struct RoutineExampleList: View {
    var choose: (RoutineExample) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("Start from an example").acornSectionLabel()
            VStack(spacing: 0) {
                ForEach(Array(RoutineExample.all.enumerated()), id: \.element.id) { i, example in
                    if i > 0 { RowDivider(inset: 56) }
                    Button { choose(example) } label: {
                        HStack(spacing: 12) {
                            SymbolTile(example.symbol, tint: AcornColor.sky, size: 32)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(example.name).font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink)
                                Text(example.line).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2)
                            }
                            Spacer(minLength: 8)
                            Text(example.schedule.humanText).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                                .multilineTextAlignment(.trailing).lineLimit(2)
                        }
                        .padding(.horizontal, 12).padding(.vertical, 9)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.acornRow)
                    .accessibilityElement(children: .combine)
                    .accessibilityHint("Opens it in the editor")
                }
            }
            .acornSurface()
        }
    }
}

/// "Start from an example" in the editor of a new routine.
struct RoutineExampleMenu: View {
    var choose: (RoutineExample) -> Void

    var body: some View {
        Menu {
            ForEach(RoutineExample.all) { example in
                Button(example.name, systemImage: example.symbol) { choose(example) }
            }
        } label: {
            Label("Start From an Example", systemImage: "lightbulb")
        }
        .menuStyle(.button)
        #if os(macOS)
        .buttonStyle(.acornSecondary(small: true)).menuIndicator(.hidden)
        .fixedSize()
        #endif
    }
}

// MARK: - State in words

extension Routine {
    /// The options that differ from the default, in words.
    func optionWords(model: (Brain) -> String) -> [String] {
        let o = options
        var parts: [String] = []
        if let brain = o.brain { parts.append(model(brain)) }
        if o.beside { parts.append("Beside the chat") }
        if triggers.contains(where: { $0.type == .schedule }) {
            switch o.missed {
            case .runOnce: break
            case .skip: parts.append("Skips missed runs")
            case .tell: parts.append("Tells you about missed runs")
            }
        }
        if let end = o.endsAt, endedAt == nil { parts.append("Until " + end.formatted(date: .abbreviated, time: .omitted)) }
        if o.maxRuns > 0 { parts.append("\(min(runCount, o.maxRuns)) of \(o.maxRuns) runs done") }
        if !o.remember { parts.append("Does not remember") }
        return parts
    }

    /// Why it stopped by itself, or nil.
    var endedText: String? {
        guard !enabled, endedAt != nil else { return nil }
        switch endedReason {
        case .runs: return maxRuns.map { $0 == 1 ? "Ended after its run" : "Ended after \($0.formatted()) runs" } ?? "Ended after its last run"
        default: return "Ended: its last day is over"
        }
    }

    var missedText: String? {
        guard let m = missedRuns, m.count > 0 else { return nil }
        let last = Calendar.current.isDateInToday(m.last) ? m.last.formatted(date: .omitted, time: .shortened)
            : m.last.formatted(.dateTime.weekday(.abbreviated).day().month(.abbreviated).hour().minute())
        return m.count == 1 ? "Missed a run: \(last)" : "Missed \(m.count.formatted()) runs, the last: \(last)"
    }

    var pausedText: String? {
        guard enabled, let t = pausedByServer.first else { return nil }
        return t.type == .watch ? "Paused after failed checks" : "Paused after failed runs"
    }
}

/// One line about a routine that needs a look: it paused itself or missed
/// runs. With Resume where that helps.
struct RoutineStateLine: View {
    var routine: Routine
    @Environment(AcornStore.self) private var store
    @State private var busy = false

    var body: some View {
        if let paused = routine.pausedText {
            HStack(spacing: 6) {
                label(paused, "pause.circle", AcornColor.rust)
                Button("Resume") {
                    busy = true
                    Task {
                        do { try await store.resume(routine); Haptics.success() } catch { store.report(error) }
                        busy = false
                    }
                }
                .buttonStyle(.borderless)
                .font(.acornCaption.weight(.semibold))
                .tint(AcornColor.accent)
                .disabled(busy)
                .accessibilityLabel("Resume \(routine.name)")
            }
        } else if let missed = routine.missedText {
            label(missed, "clock.badge.exclamationmark", AcornColor.amber)
        }
    }

    private func label(_ text: String, _ symbol: String, _ tint: Color) -> some View {
        HStack(spacing: 4) {
            Image(systemName: symbol).font(.system(size: 10, weight: .semibold)).foregroundStyle(tint)
            Text(text).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2)
        }
        .accessibilityElement(children: .combine)
    }
}

// MARK: - Reports

/// What the routine told the user before, and "Forget". The runs get the
/// last of these, so that they do not say the same again.
struct RoutineReportsSection: View {
    var routine: Routine
    @Environment(AcornStore.self) private var store
    @State private var reports: [RoutineReport]?
    @State private var showsAll = false
    @State private var confirms = false
    @State private var error: AcornError?

    private static let short = 3

    var body: some View {
        if routine.options.remember || routine.reportCount > 0 {
            Section {
                if let error {
                    ErrorMessageView(error) { Task { await load() } }
                } else if let reports {
                    if reports.isEmpty {
                        Text("Nothing yet. What the routine tells you is kept here.").foregroundStyle(AcornColor.inkSecondary)
                    }
                    ForEach(showsAll ? reports : Array(reports.prefix(Self.short))) { r in
                        VStack(alignment: .leading, spacing: 2) {
                            Text(PlainText.fromMarkdown(r.text)).font(.acornCallout).foregroundStyle(AcornColor.ink).lineLimit(showsAll ? 12 : 3)
                                .textSelection(.enabled)
                            Text(r.createdAt.formatted(.dateTime.day().month(.abbreviated).hour().minute())).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                        }
                        .accessibilityElement(children: .combine)
                    }
                    if !reports.isEmpty {
                        HStack {
                            if reports.count > Self.short {
                                Button(showsAll ? "Show Less" : "Show All \(reports.count)") { Motion.toggle(opening: !showsAll) { showsAll.toggle() } }.buttonStyle(.acornLink(.acornCallout))
                            }
                            Spacer()
                            Button("Forget All", role: .destructive) { confirms = true }.buttonStyle(.acornLink(.acornCallout, tint: AcornColor.rust))
                                .confirmationDialog("Forget what it told you?", isPresented: $confirms, titleVisibility: .visible) {
                                    Button("Forget", role: .destructive) { forget() }
                                } message: {
                                    Text("The next run may tell you the same things again. The chat stays as it is.")
                                }
                        }
                    }
                } else {
                    HStack { Spacer(); ProgressView().controlSize(.small); Spacer() }
                }
            } header: {
                Text("What it told you")
            } footer: {
                Text(routine.options.remember ? "New runs know this and do not repeat it." : "New runs do not look at this: “Remember” is off.")
            }
            .task(id: routine.reportCount) { await load() }
        }
    }

    private func load() async {
        do { reports = try await store.routineReports(routine.id); error = nil } catch is CancellationError {} catch { self.error = AcornError.from(error) }
    }

    private func forget() {
        Task {
            do { try await store.forgetReports(routine.id); reports = []; Haptics.success() } catch { self.error = AcornError.from(error) }
        }
    }
}

// MARK: - Sheets from the thread

/// A routine sheet over the main window, opened from a card in a thread.
public enum RoutineSheet: Identifiable, Hashable, Sendable {
    case detail(String)
    case edit(String)
    case new(botId: String)
    /// "Edit" on a routine a bot suggested.
    case suggestion(Item)

    public var id: String {
        switch self {
        case .detail(let id): return "detail-" + id
        case .edit(let id): return "edit-" + id
        case .new(let bot): return "new-" + bot
        case .suggestion(let item): return "suggestion-" + item.id
        }
    }
}

struct RoutineSheetView: View {
    var sheet: RoutineSheet
    @Environment(AcornStore.self) private var store

    var body: some View {
        switch sheet {
        case .detail(let id): RoutineDetail(routineId: id)
        case .edit(let id): RoutineEditor(routine: store.routines.first { $0.id == id }, botId: "")
        case .new(let botId): RoutineEditor(routine: nil, botId: botId)
        case .suggestion(let item): RoutineEditor(suggestion: item)
        }
    }
}

extension View {
    /// The routine sheets of the main window (Mac) or the tabs (iPhone).
    func routineSheets(_ app: AppModel, store: AcornStore) -> some View {
        sheet(item: Binding(get: { app.routineSheet }, set: { app.routineSheet = $0 })) { s in
            RoutineSheetView(sheet: s).environment(store).environment(app)
        }
    }
}
