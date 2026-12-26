import SwiftUI
import AcornKit

/// The card of a batch in the chat where it was started: one live row for
/// each task.
struct TaskCardView: View {
    var item: Item
    var data: TasksCardData
    var bot: Bot
    @Environment(AcornStore.self) private var store

    var body: some View {
        let tasks = store.tasks(ids: data.taskIds)
        let open = tasks.filter(\.state.isOpen)
        let deleted = tasks.isEmpty && data.taskIds.allSatisfy(store.deletedTasks.contains)
        BotRowFrame(bot: bot, showsAvatar: false) {
            VStack(spacing: 0) {
                HStack(spacing: 8) {
                    Image(systemName: "square.stack.3d.up.fill").font(.system(size: 11, weight: .semibold)).foregroundStyle(AcornColor.accent).accessibilityHidden(true)
                    Text(data.taskIds.count == 1 ? "Background task" : "\(data.taskIds.count) background tasks")
                        .font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary)
                    Spacer(minLength: 8)
                    if !tasks.isEmpty {
                        Text(TaskWords.summary(tasks)).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
                            .contentTransition(.opacity)
                    }
                    if open.count > 1 {
                        Button("Stop All") { store.attempt { try await $0.stopTasks(batch: data.batchId) } }
                            .buttonStyle(.acornLink(tint: AcornColor.rust))
                            .accessibilityIdentifier("tasks.stopAll")
                            .transition(.opacity)
                    }
                }
                .padding(.horizontal, 12).padding(.vertical, 8)
                RowDivider(inset: 0)
                if tasks.isEmpty {
                    placeholder(deleted: deleted)
                } else {
                    ForEach(Array(tasks.enumerated()), id: \.element.id) { i, task in
                        if i > 0 { RowDivider(inset: 44) }
                        // The only task has room for more of its result.
                        TaskRow(task: task, lines: tasks.count == 1 ? 3 : 1)
                    }
                }
            }
            .frame(maxWidth: 520, alignment: .leading)
            .acornClipped(radius: Radius.l)
            .background(AcornColor.surface, in: RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
            .animation(Motion.standard, value: tasks.map(\.state))
        }
        .task(id: data.batchId) {
            if tasks.count < data.taskIds.count && !deleted { try? await store.loadBatch(data.batchId) } // without an answer the card names them
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Background tasks")
    }

    /// Before the tasks are loaded (or after they were deleted) the card
    /// still names them.
    private func placeholder(deleted: Bool) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            ForEach(Array((item.text ?? "").split(separator: "\n").enumerated()), id: \.offset) { _, title in
                Text(title).font(.acornCallout).foregroundStyle(AcornColor.inkTertiary).strikethrough(deleted).lineLimit(1)
            }
            if deleted { Text("Deleted").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
    }
}

/// Why the tasks of a marker are not here.
enum MissingTasks: Equatable {
    case loading, failed(AcornError), deleted

    /// Asks the server for them. It keeps no trace of a deleted task, so what it does not send is gone.
    static func look(for data: TaskResultsData, in store: AcornStore) async -> Self {
        if store.deletedTasks.isSuperset(of: data.taskIds) { return .deleted }
        do { try await store.loadBatch(data.batchId) } catch { return .failed(AcornError.from(error)) }
        return .deleted
    }
}

/// The line in the chat where the bot reads results: it says why the bot
/// speaks now. Opens to the list of the tasks.
struct TaskResultsMarker: View {
    var data: TaskResultsData
    @Environment(AcornStore.self) private var store
    @State private var expanded = false
    @State private var missing = MissingTasks.loading

    private var count: Int { data.done + data.failed + data.stopped }

    private var title: String {
        if count == 1 { return data.failed == 1 ? String(localized: "A background task failed") : data.stopped == 1 ? String(localized: "A background task was stopped") : String(localized: "A background task is done") }
        if data.failed + data.stopped == 0 { return String(localized: "\(count) background tasks are done") }
        var parts = [String(localized: "\(data.done) of \(count) background tasks done")]
        if data.failed > 0 { parts.append(String(localized: "\(data.failed) failed")) }
        if data.stopped > 0 { parts.append(String(localized: "\(data.stopped) stopped")) }
        return parts.joined(separator: " · ")
    }

    var body: some View {
        let tint = data.failed > 0 ? AcornColor.rust : AcornColor.moss
        VStack(spacing: 8) {
            Button { Motion.toggle(opening: !expanded) { expanded.toggle() } } label: {
                HStack(spacing: 6) {
                    Image(systemName: "square.stack.3d.up.fill").font(.system(size: 10, weight: .semibold)).foregroundStyle(tint).accessibilityHidden(true)
                    Text(title).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
                    Image(systemName: "chevron.down").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                        .rotationEffect(.degrees(expanded ? 180 : 0))
                }
                .padding(.horizontal, 12).padding(.vertical, 6)
                .acornPill(tint.opacity(0.08), stroke: tint.opacity(0.2))
            }
            .buttonStyle(.plain)
            .accessibilityHint(expanded ? "Hides the tasks" : "Shows the tasks")
            if expanded {
                let tasks = store.tasks(ids: data.taskIds)
                VStack(spacing: 0) {
                    ForEach(Array(tasks.enumerated()), id: \.element.id) { i, task in
                        if i > 0 { RowDivider(inset: 44) }
                        TaskRow(task: task, lines: 2)
                    }
                    if tasks.isEmpty { placeholder.padding(12) }
                }
                .frame(maxWidth: 520)
                .acornSurface(radius: Radius.l)
                .transition(.reveal)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 4)
        // Again when the last of them goes: the open list then says why it is empty.
        .task(id: store.tasks(ids: data.taskIds).isEmpty) { if store.tasks(ids: data.taskIds).isEmpty { await load() } }
    }

    @ViewBuilder private var placeholder: some View {
        switch missing {
        case .loading: ProgressView().controlSize(.small)
        case .failed(let error): ErrorMessageView(error) { Task { await load() } }
        case .deleted: Text("These tasks were deleted.").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
        }
    }

    private func load() async {
        missing = .loading
        missing = await MissingTasks.look(for: data, in: store)
    }
}

/// Above the message field while tasks of this chat run: how many, with a
/// way to each and to stop them, wherever the reader is in the thread.
struct TaskStrip: View {
    var chatId: String
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var expanded = false

    var body: some View {
        let open = store.openTasks(chat: chatId)
        Group {
            if !open.isEmpty { strip(open).transition(.opacity) }
        }
        .animation(Motion.standard, value: open.map(\.id))
        .onChange(of: open.isEmpty) { _, none in if none { expanded = false } }
    }

    private func strip(_ open: [BotTask]) -> some View {
        let only = open.count == 1 ? open.first : nil
        let state: TaskState = open.contains { $0.state == .waiting } ? .waiting : open.contains { $0.state == .running } ? .running : .queued
        return VStack(spacing: 0) {
            if expanded && only == nil {
                ScrollView {
                    VStack(spacing: 0) {
                        ForEach(open) { task in
                            TaskRow(task: task)
                            RowDivider(inset: 44)
                        }
                    }
                }
                .frame(maxHeight: min(CGFloat(open.count) * 48, 216))
                .scrollBounceBehavior(.basedOnSize)
                .transition(.reveal)
            }
            HStack(spacing: 4) {
                Button {
                    if let only { app.open(task: only) } else { Motion.toggle(opening: !expanded) { expanded.toggle() } }
                } label: {
                    HStack(spacing: 8) {
                        TaskStateIcon(state: state, size: 20)
                        // Beside a long title the step had room for two letters: then
                        // the title stands alone.
                        ViewThatFits(in: .horizontal) {
                            HStack(spacing: 8) {
                                title(only, open).fixedSize()
                                if let only { step(only).frame(minWidth: textScaled(72), idealWidth: textScaled(72), maxWidth: .infinity, alignment: .leading) }
                            }
                            title(only, open).frame(minWidth: 0, idealWidth: 0, maxWidth: .infinity, alignment: .leading)
                        }
                        Spacer(minLength: 4)
                        if let only { TaskClock(task: only).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary) }
                        Image(systemName: only == nil ? "chevron.up" : "chevron.right").font(.system(size: 8, weight: .bold))
                            .foregroundStyle(AcornColor.inkTertiary)
                            .rotationEffect(.degrees(expanded && only == nil ? 180 : 0))
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(only.map { "\($0.title), \($0.line)" } ?? TaskWords.open(open))
                .accessibilityHint(only == nil ? "Shows the tasks" : "Opens the task")
                .accessibilityIdentifier("tasks.strip")
                Button { store.attempt { try await $0.stopTasks(chat: chatId) } } label: { Image(systemName: "stop.fill") }
                    .buttonStyle(.acornIcon(size: 24))
                    .help(only == nil ? "Stop all tasks" : "Stop this task")
                    .accessibilityLabel(only == nil ? "Stop all tasks" : "Stop this task")
                    .accessibilityIdentifier("tasks.strip.stop")
            }
            .padding(.leading, 10).padding(.trailing, 8)
            .frame(minHeight: textScaled(36))
        }
        .clipShape(RoundedRectangle(cornerRadius: Radius.panel, style: .continuous))
        .acornFloating(radius: Radius.panel)
        .threadWidth(beyond: 40)
    }
}

extension TaskStrip {
    private func title(_ only: BotTask?, _ open: [BotTask]) -> some View {
        Text(only?.title ?? TaskWords.open(open)).font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
    }

    private func step(_ task: BotTask) -> some View {
        Text(task.line).font(.acornCaption).foregroundStyle(task.state == .waiting ? AcornColor.amber : AcornColor.inkSecondary).lineLimit(1)
            .contentTransition(.opacity)
    }
}

/// The small sign on a bot's row: how many of its tasks are open.
struct TaskCountBadge: View {
    var chatId: String
    /// On the selected row of the Mac sidebar the system's label style reads best.
    var style = AnyShapeStyle(AcornColor.accent)
    @Environment(AcornStore.self) private var store

    var body: some View {
        let n = store.openTasks(chat: chatId).count
        if n > 0 {
            HStack(spacing: 3) {
                Image(systemName: "square.stack.3d.up.fill").font(.system(size: 9, weight: .semibold)).accessibilityHidden(true)
                Text("\(n)").font(.acornMicro.weight(.semibold)).monospacedDigit()
            }
            .foregroundStyle(style)
            .help(n == 1 ? "1 background task" : "\(n) background tasks")
            .accessibilityLabel(n == 1 ? "1 background task" : "\(n) background tasks")
        }
    }
}
