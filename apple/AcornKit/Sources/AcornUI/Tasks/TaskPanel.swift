import SwiftUI
import AcornKit

/// A task's own thread with its header: beside the chat on the Mac (or in
/// its place in a narrow window).
struct TaskPanel: View {
    var taskId: String
    /// In place of the chat: "Back" instead of a close button.
    var takesPage = false
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    var body: some View {
        if let task = store.task(taskId) {
            VStack(spacing: 0) {
                TaskHeader(task: task, takesPage: takesPage) { app.panel = nil }
                RowDivider(inset: 0)
                ThreadView(task: task, standIn: store.standIn(for: task), takesCommands: takesPage).id(task.id)
            }
            .background(AcornColor.canvas)
            .task(id: "\(task.id) \(task.state.isOpen)") { try? await store.loadTask(task.id) }
        } else {
            TaskGone(taskId: taskId) { app.panel = nil }
        }
    }
}

/// Title, state, time and what can be done.
struct TaskHeader: View {
    var task: BotTask
    var takesPage: Bool
    var onClose: () -> Void

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            if takesPage {
                Button(action: onClose) { Image(systemName: "chevron.left") }
                    .buttonStyle(.acornIcon(size: 28))
                    .help("Back to the chat")
                    .accessibilityLabel("Back")
                    .accessibilityIdentifier("task.close")
            }
            TaskStateIcon(state: task.state, size: 28)
            VStack(alignment: .leading, spacing: 2) {
                Text(task.title).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
                TaskFacts(task: task)
            }
            Spacer(minLength: 4)
            TaskMainButton(task: task)
            Menu { TaskMenuItems(task: task, inside: true) } label: { Image(systemName: "ellipsis") }
                .menuStyle(.button).menuIndicator(.hidden)
                .buttonStyle(.acornIcon(size: 28))
                .fixedSize()
                .accessibilityLabel("More")
            if !takesPage {
                Button(action: onClose) { Image(systemName: "xmark") }
                    .buttonStyle(.acornIcon(size: 28))
                    .help("Close the task's panel. The task goes on.")
                    .accessibilityLabel("Close")
                    .accessibilityIdentifier("task.close")
            }
        }
        .padding(.horizontal, 14).padding(.vertical, 10)
    }
}

/// "Working · 1m 20s · Scout · Haiku".
struct TaskFacts: View {
    var task: BotTask
    @Environment(AcornStore.self) private var store

    var body: some View {
        HStack(spacing: 4) {
            Text(task.state.label).foregroundStyle(task.state == .stopped || task.state == .queued ? AcornColor.inkSecondary : task.state.tint).fixedSize()
            if task.startedAt != nil {
                Text("·")
                TaskClock(task: task).fixedSize()
            }
            if !rest.isEmpty { Text("· " + rest).lineLimit(1).truncationMode(.tail) }
        }
        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
        .accessibilityElement(children: .combine)
    }

    private var rest: String {
        var parts: [String] = []
        // Only when another bot does the work: else it is the chat's own bot.
        if task.workerId != task.botId, let worker = store.bot(task.workerId) { parts.append(worker.name.isolated) }
        if task.kind == .command { parts.append(String(localized: "Command")) }
        else if let brain = task.brain ?? store.bot(task.workerId)?.brain, let name = store.modelName(for: brain) { parts.append(name) }
        if let u = task.usage, u.inputTokens + u.outputTokens > 0 { parts.append((u.inputTokens + u.outputTokens).tokens) }
        return parts.joined(separator: " · ")
    }
}

/// Stop while it is open, Try again after it failed or was stopped.
struct TaskMainButton: View {
    var task: BotTask
    @Environment(AcornStore.self) private var store
    @State private var busy = false

    var body: some View {
        Group {
            if task.state.isOpen {
                Button("Stop") { run { try await store.stopTask(task.id) } }
                    .buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                    .accessibilityIdentifier("task.stop")
            } else if task.state != .done {
                Button("Try Again") { run { try await store.retryTask(task.id) } }
                    .buttonStyle(.acornSecondary(small: true))
                    .accessibilityIdentifier("task.retry")
            }
        }
        .disabled(busy)
        .fixedSize()
    }

    private func run(_ call: @escaping @MainActor () async throws -> Void) {
        busy = true
        Haptics.tap()
        Task {
            do { try await call() } catch { store.report(error) }
            busy = false
        }
    }
}

/// A link to a task that is gone, or that this list does not hold yet.
struct TaskGone: View {
    var taskId: String
    var onClose: () -> Void
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?

    var body: some View {
        Group {
            if store.deletedTasks.contains(taskId) {
                EmptyStateView(symbol: "square.stack.3d.up.slash", title: String(localized: "Task not found"), message: String(localized: "It may have been deleted.")) {
                    Button("Close", action: onClose).buttonStyle(.acornSecondary(small: true))
                }
            } else if let error {
                VStack(spacing: Space.m) {
                    ErrorMessageView(error) { Task { await load() } }
                    Button("Close", action: onClose).buttonStyle(.acornSecondary(small: true))
                }
                .frame(maxWidth: 420)
                .padding(Space.l)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .background(AcornColor.canvas)
        .task(id: taskId) { await load() }
    }

    private func load() async {
        error = nil
        do { try await store.loadTask(taskId) } catch {
            let e = AcornError.from(error)
            if e.code != "cancelled" { self.error = e }
        }
    }
}

/// The top of a task's thread: where it comes from.
struct TaskIntro: View {
    var task: BotTask
    @Environment(AcornStore.self) private var store

    var body: some View {
        let owner = store.bot(task.botId)?.name.isolated ?? String(localized: "the bot")
        VStack(spacing: 4) {
            Text(task.startedByUser ? "You started this in the background" : "\(owner) started this in the background")
                .font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary)
            Text(note(owner)).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).multilineTextAlignment(.center)
                .frame(maxWidth: 380)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 10)
    }

    private func note(_ owner: String) -> String {
        let when = task.createdAt.formatted(date: Calendar.current.isDateInToday(task.createdAt) ? .omitted : .abbreviated, time: .shortened)
        if task.kind == .command { return task.state.isOpen ? String(localized: "\(when). The command runs on the server. The chat with \(owner) stays free.") : String(localized: "\(when). The command ran on the server.") }
        return String(localized: "\(when). It has its own conversation, so the chat with \(owner) stays free.") + " " + (task.state.isOpen ? String(localized: "Write here to change what it does.") : String(localized: "Write here to ask for more."))
    }
}

/// What the bot told the task to do: the first message of its thread, and
/// later ones that change the job.
struct TaskOrderView: View {
    var item: Item
    var isFirst: Bool
    @Environment(AcornStore.self) private var store
    @State private var expanded = false
    static let foldLines = 8

    /// `code` and **bold** as such; line breaks and lists stay as written.
    static func inline(_ text: String) -> AttributedString {
        (try? AttributedString(markdown: text, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(text)
    }

    var body: some View {
        let text = item.text ?? ""
        let long = text.count > 420 || text.split(separator: "\n", omittingEmptySubsequences: false).count > Self.foldLines
        VStack(alignment: .leading, spacing: 6) {
            Text(isFirst ? "The task" : "New directions from \(store.bot(item.author.id)?.name ?? item.author.name ?? String(localized: "the bot"))").acornSectionLabel()
            Text(Self.inline(text)).font(.acornBody).foregroundStyle(AcornColor.ink).textSelection(.enabled)
                .lineLimit(expanded ? nil : Self.foldLines)
                .fixedSize(horizontal: false, vertical: true)
            if long {
                Button(expanded ? "Show Less" : "Show All") { Motion.toggle(opening: !expanded) { expanded.toggle() } }
                    .buttonStyle(.acornLink)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
        .acornSurface(AcornColor.sunken.opacity(0.6))
        .contextMenu { Button("Copy", systemImage: "doc.on.doc") { Clipboard.copy(text) } }
    }
}

/// In place of the message field for a command: it reads no messages.
struct TaskCommandBar: View {
    var task: BotTask

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "terminal").font(.system(size: 13, weight: .semibold)).foregroundStyle(AcornColor.inkSecondary)
            Text(text).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).lineLimit(4).textSelection(.enabled)
            Spacer(minLength: 4)
        }
        .padding(.horizontal, 14).padding(.vertical, 10)
        .acornFloating(radius: Radius.panel)
        .threadWidth(beyond: 40)
    }

    private var text: String {
        switch task.state {
        case .queued: String(localized: "The command starts when a place is free.")
        case .running, .waiting: String(localized: "The command is running. Its output shows here.")
        case .done: String(localized: "The command has ended.")
        case .failed: task.exitCode.map { String(localized: "The command ended with code \($0).") } ?? task.error ?? String(localized: "The command failed.")
        case .stopped: String(localized: "The command was stopped.")
        }
    }
}

#if os(iOS)
/// A task opened from the Library.
struct TaskRoute: Hashable { var id: String }

/// A task's thread on the iPhone, pushed from its chat or from the list.
struct PhoneTask: View {
    var taskId: String
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        Group {
            if let task = store.task(taskId) {
                MainChrome { ThreadView(task: task, standIn: store.standIn(for: task), takesCommands: true) }
                    .toolbar { toolbar(task) }
                    .task(id: "\(task.id) \(task.state.isOpen)") { try? await store.loadTask(task.id) }
            } else {
                TaskGone(taskId: taskId) { dismiss() }
            }
        }
        .navigationTitle(store.task(taskId)?.title ?? String(localized: "Task"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar(app.phoneTab == .bots && !app.botListOnScreen ? .hidden : .automatic, for: .tabBar)
        .onAppear { if app.phoneTab == .bots { app.botListOnScreen = false } }
    }

    @ToolbarContentBuilder private func toolbar(_ task: BotTask) -> some ToolbarContent {
        ToolbarItem(placement: .principal) {
            ThreadTitle(name: task.title) {
                TaskStateIcon(state: task.state, size: 28)
            } status: {
                Group {
                    Text(task.state.label)
                    if task.startedAt != nil {
                        Text("·")
                        TaskClock(task: task)
                    }
                }
                .foregroundStyle(task.state == .stopped || task.state == .queued ? AcornColor.inkSecondary : task.state.tint)
            }
        }
        ToolbarItem(placement: .topBarTrailing) {
            Menu {
                TaskMenuItems(task: task, inside: true) {
                    dismiss()
                    app.delete(task: task)
                }
            } label: {
                Image(systemName: "ellipsis")
            }
            .accessibilityLabel("Task actions")
            .accessibilityIdentifier("task.menu")
        }
        .sharedBackgroundVisibility(.hidden)
    }
}
#endif

/// The command of a task and what it prints, live.
struct TaskOutputView: View {
    var items: [Item]

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            ForEach(items) { item in
                if case .toolCall(let call) = item.payload {
                    CodeBlockView(code: call.input?["command"]?.stringValue ?? call.title, language: "sh", label: String(localized: "Command"), wraps: true)
                    if let output = call.output?.trimmingCharacters(in: .newlines), !output.isEmpty {
                        CodeBlockView(code: output, language: nil, label: String(localized: "Output"), wraps: true)
                    } else {
                        Text(item.status == .streaming ? "No output yet." : "It printed nothing.")
                            .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
