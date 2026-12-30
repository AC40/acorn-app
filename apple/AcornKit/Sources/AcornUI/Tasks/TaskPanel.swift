import SwiftUI
import AcornKit

struct TaskPanel: View {
    var taskId: String
    var takesPage = false
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.standsInSidePane) private var standsInPane

    var body: some View {
        if let task = store.task(taskId) {
            VStack(spacing: 0) {
                if standsInPane {
                    TaskPaneHead(task: task) { app.panel = nil }
                } else {
                    #if os(macOS)
                    if !takesPage { TaskHeader(task: task) { app.panel = nil } }
                    #else
                    TaskHeader(task: task) { app.panel = nil }
                    RowDivider(inset: 0)
                    #endif
                }
                ThreadView(task: task, standIn: store.standIn(for: task), takesCommands: takesPage).id(task.id)
            }
            .background(standsInPane ? Color.clear : AcornColor.canvas)
            #if os(macOS)
            .toolbar { if takesPage { pageToolbar(task) } }
            #endif
            .loads(id: "\(task.id) \(task.state.isOpen)") { try? await store.loadTask(task.id) }
        } else {
            TaskGone(taskId: taskId) { app.panel = nil }
        }
    }

    #if os(macOS)
    @ToolbarContentBuilder private func pageToolbar(_ task: BotTask) -> some ToolbarContent {
        ToolbarItem(placement: .principal) {
            ToolbarTitle(title: task.title) { TaskStateIcon(state: task.state, size: 22) } detail: { TaskFacts(task: task) }
        }
        ToolbarItemGroup(placement: .primaryAction) {
            TaskMainButton(task: task, look: .barButton)
            Menu { TaskMenuItems(task: task, inside: true, besideMainButton: true) } label: { Image(systemName: "ellipsis") }
                .menuIndicator(.hidden).accessibilityLabel("More")
        }
    }
    #endif
}

struct TaskHeader: View {
    var task: BotTask
    var onClose: () -> Void

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            TaskStateIcon(state: task.state, size: 28)
            VStack(alignment: .leading, spacing: 2) {
                Text(task.title).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
                TaskFacts(task: task)
            }
            Spacer(minLength: 4)
            TaskMainButton(task: task)
            Menu { TaskMenuItems(task: task, inside: true, besideMainButton: true) } label: { Image(systemName: "ellipsis") }
                .menuStyle(.button).menuIndicator(.hidden)
                .buttonStyle(.acornIcon(size: 28))
                .fixedSize()
                .accessibilityLabel("More")
            Button(action: onClose) { Image(systemName: "xmark") }
                .buttonStyle(.acornIcon(size: 28))
                .help("Close the task's panel. The task goes on.")
                .accessibilityLabel("Close")
                .accessibilityIdentifier("task.close")
        }
        .padding(.horizontal, 14).padding(.vertical, 10)
    }
}

struct TaskPaneHead: View {
    var task: BotTask
    var onClose: () -> Void

    var body: some View {
        PaneHead(closes: "task.close", onLeave: onClose) {
            VStack(alignment: .leading, spacing: 2) {
                Text(task.title).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 5) {
                    TaskStateIcon(state: task.state, size: 16).accessibilityHidden(true)
                    TaskFacts(task: task)
                }
            }
        } controls: {
            TaskMainButton(task: task, look: .icon)
            Menu { TaskMenuItems(task: task, inside: true, besideMainButton: true) } label: { Image(systemName: "ellipsis") }
                .menuStyle(.button).menuIndicator(.hidden)
                .buttonStyle(.acornIcon(size: PanelMetrics.control))
                .fixedSize()
                .accessibilityLabel("More")
        }
    }
}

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
        if task.workerId != task.botId, let worker = store.bot(task.workerId) { parts.append(worker.name.isolated) }
        if task.kind == .command { parts.append(String(localized: "Command")) }
        else if let brain = task.brain ?? store.bot(task.workerId)?.brain, let name = store.modelName(for: brain) { parts.append(name) }
        if let u = task.usage, u.inputTokens + u.outputTokens > 0 { parts.append((u.inputTokens + u.outputTokens).tokens) }
        return parts.joined(separator: " · ")
    }
}

struct TaskMainButton: View {
    var task: BotTask
    var look = Look.words
    @Environment(AcornStore.self) private var store
    @State private var busy = false

    enum Look {
        case words
        case icon
        #if os(macOS)
        case barButton
        #endif
    }

    var body: some View {
        Group {
            if task.state.isOpen {
                step(String(localized: "Stop"), "stop.fill", tint: AcornColor.rust, help: String(localized: "Stop the task")) { try await store.stopTask(task.id) }
                    .accessibilityIdentifier("task.stop")
            } else if task.state != .done {
                step(String(localized: "Try Again"), "arrow.clockwise", tint: nil, help: String(localized: "Run the task again")) { try await store.retryTask(task.id) }
                    .accessibilityIdentifier("task.retry")
            }
        }
        .disabled(busy)
        .fixedSize()
    }

    @ViewBuilder private func step(_ title: String, _ symbol: String, tint: Color?, help: String, _ call: @escaping @MainActor () async throws -> Void) -> some View {
        switch look {
        case .words:
            Button(title) { run(call) }.buttonStyle(.acornSecondary(small: true, tint: tint))
        case .icon:
            Button { run(call) } label: { Image(systemName: symbol).foregroundStyle(tint ?? AcornColor.inkSecondary) }
                .buttonStyle(.acornIcon(size: PanelMetrics.control))
                .help(help)
                .accessibilityLabel(title)
        #if os(macOS)
        case .barButton:
            Button { run(call) } label: { Label(title, systemImage: symbol).foregroundStyle(tint ?? Color.primary).clickableWhereItsBarButtonLightsUp() }
                .help(help)
                .accessibilityLabel(title)
        #endif
        }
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

struct TaskGone: View {
    var taskId: String
    var onClose: () -> Void
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?
    @Environment(\.standsInSidePane) private var standsInPane

    var body: some View {
        Group {
            if store.deletedTasks.contains(taskId) {
                EmptyStateView(symbol: "square.stack.3d.up.slash", title: String(localized: "Task not found"), message: String(localized: "It may have been deleted.")) {
                    Button("Close", action: onClose).buttonStyle(.acornSecondary(small: true))
                }
            } else if let error {
                VStack(spacing: Space.m) {
                    ErrorMessageView(error, reload: load)
                    Button("Close", action: onClose).buttonStyle(.acornSecondary(small: true))
                }
                .frame(maxWidth: 420)
                .padding(Space.l)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .background(standsInPane ? Color.clear : AcornColor.canvas)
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

struct TaskOrderView: View {
    var item: Item
    var isFirst: Bool
    @Environment(AcornStore.self) private var store
    @State private var expanded = false
    static let foldLines = 8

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
struct TaskRoute: Hashable { var id: String }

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
                    .loads(id: "\(task.id) \(task.state.isOpen)") { try? await store.loadTask(task.id) }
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
    }
}
#endif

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
