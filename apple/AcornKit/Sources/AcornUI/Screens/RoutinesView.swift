import SwiftUI

/// All routines, grouped by bot (or one bot's routines).
public struct RoutinesView: View {
    var botId: String?
    @Environment(AcornStore.self) private var store
    @State private var editing: RoutineEditorRequest?
    @State private var showing: RoutineRef?
    @AppStorage(RoutineLayout.key) private var layout = RoutineLayout.list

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
                    PageHeader(String(localized: "Routines"), String(localized: "Bots wake up on a schedule or when something happens, like new mail, and tell you when there's something worth knowing.")) {
                        if !store.bots.isEmpty {
                            Button { editing = RoutineEditorRequest(routine: nil, botId: store.bots.first?.id) } label: { Label("New Routine", systemImage: "plus") }
                                .buttonStyle(.acornPrimary(small: true))
                                .keyboardShortcut("n", modifiers: [.command, .shift])
                        }
                    }
                }
                if store.bots.isEmpty, store.hasLoaded {
                    FirstBotState(symbol: "clock.arrow.circlepath", message: String(localized: "A routine is work that a bot does by itself, so it needs a bot."))
                } else if list.isEmpty {
                    EmptyStateView(symbol: "clock.arrow.circlepath", title: String(localized: "No routines yet"),
                                   message: String(localized: "Ask a bot to \"check my inbox every morning\", add your own, or start from an example.")) {
                        if botId != nil {
                            Button("New Routine") { editing = RoutineEditorRequest(routine: nil, botId: botId) }.buttonStyle(.acornPrimary(small: true))
                        }
                    }
                    .frame(maxWidth: .infinity)
                    if let first = botId ?? store.bots.first?.id {
                        RoutineExampleList { editing = RoutineEditorRequest(botId: first, draft: $0.input(botId: first)) }
                    }
                } else {
                    SegmentedChoice(String(localized: "View"), selection: $layout, options: RoutineLayout.allCases) { $0.title }.fixedSize()
                    if layout == .week { RoutineWeekView(botId: botId) { showing = RoutineRef(id: $0) } } else { VStack(spacing: 0) {
                        ForEach(Array(list.enumerated()), id: \.element.id) { idx, routine in
                            if idx > 0 { RowDivider(inset: 56) }
                            RoutineRow(routine: routine, showsBot: botId == nil,
                                       onOpen: { showing = RoutineRef(id: routine.id) },
                                       onEdit: { editing = RoutineEditorRequest(routine: routine, botId: routine.botId) },
                                       onDuplicate: { editing = RoutineEditorRequest(botId: routine.botId, draft: routine.copy()) })
                        }
                    }
                    .acornGroup() }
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
        .background(botId == nil ? AcornColor.page : .clear)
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
        .groupRow(vertical: 10)
        .opens(onOpen)
        .contextMenu {
            Button("Open", systemImage: "list.bullet.rectangle", action: onOpen)
            Button("Run Now", systemImage: "play", action: run).disabled(running || routine.running)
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
        Button(action: run) {
            if running || routine.running { ProgressView().controlSize(.small) } else { Image(systemName: "play.fill") }
        }
        .buttonStyle(.acornIcon())
        .disabled(running || routine.running)
        .help(routine.running ? "Running" : "Run now")
        .accessibilityLabel("Run \(routine.name) now")
        Toggle(routine.name, isOn: Binding(get: { routine.enabled }, set: { v in Task { await store.setRoutineEnabled(routine, v) } }))
            .labelsHidden()
            .toggleStyle(.switch)
            .controlSize(.small)
            .tint(AcornColor.moss)
            .accessibilityLabel("\(routine.name) enabled")
    }

    private func run() {
        running = true
        Task {
            do { try await store.api.runRoutine(routine.id); Haptics.success() } catch { store.report(error) }
            running = false
        }
    }

    var detail: String {
        var parts = [routine.scheduleText]
        if routine.running { parts.append(routine.options.beside ? String(localized: "works beside the chat") : String(localized: "running")) }
        else if routine.enabled, let next = routine.nextRunAt { parts.append(RoutineTiming.next(next)) }
        else if !routine.enabled { parts.append(routine.endedText?.afterOtherWords ?? String(localized: "off")) }
        if routine.createdBy == .chief { parts.append(String(localized: "by the chief of staff")) }
        return parts.joined(separator: " · ")
    }
}

extension Routine {
    /// The last run failed, or a trigger paused itself or failed its last check.
    var needsAttention: Bool {
        lastStatus == .error || triggers.contains { $0.state?.pausedReason != nil || $0.state?.lastError != nil }
    }
}

enum RoutineTiming {
    /// "next in 3 hours", or "due now" when the server has not moved the time on yet.
    static func next(_ date: Date, now: Date = Date()) -> String {
        date.timeIntervalSince(now) < 30 ? String(localized: "due now") : String(localized: "next \(date.formatted(.relative(presentation: .named)))")
    }

    static func short(_ date: Date, now: Date = Date()) -> String {
        date.timeIntervalSince(now) < 30 ? String(localized: "due") : date.formatted(.relative(presentation: .numeric, unitsStyle: .narrow))
    }
}
