import SwiftUI
import AcornKit

extension TaskState {
    var symbol: String {
        switch self {
        case .queued: "clock"
        case .running: "circle.dotted"
        case .waiting: "hand.raised.fill"
        case .done: "checkmark"
        case .failed: "exclamationmark"
        case .stopped: "stop.fill"
        }
    }

    var tint: Color {
        switch self {
        case .running: AcornColor.accent
        case .waiting: AcornColor.amber
        case .done: AcornColor.moss
        case .failed: AcornColor.rust
        case .queued, .stopped: AcornColor.inkTertiary
        }
    }
}

struct TaskStateIcon: View {
    var state: TaskState
    var size: CGFloat = 22

    var body: some View {
        ZStack {
            Circle().fill(state.tint.opacity(0.13))
            if state == .running {
                SpinnerRing(color: state.tint, size: size * 0.5)
            } else {
                Image(systemName: state.symbol).font(.system(size: size * 0.45, weight: .bold)).foregroundStyle(state.tint)
                    .transition(.pop)
            }
        }
        .frame(width: textScaled(size), height: textScaled(size))
        .animation(Motion.quick, value: state)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(state.label)
    }
}

struct TaskClock: View {
    var task: BotTask

    var body: some View {
        if task.startedAt != nil {
            if task.finishedAt == nil && task.state.isOpen {
                TimelineView(.periodic(from: .now, by: 1)) { t in text(t.date) }
            } else {
                Text(DurationWords.short((task.duration(now: task.finishedAt ?? task.updatedAt) ?? 0).rounded(.down))).monospacedDigit()
            }
        }
    }

    private func text(_ now: Date) -> some View {
        Text(Self.format(task.duration(now: now) ?? 0)).monospacedDigit()
    }

    static func format(_ seconds: TimeInterval) -> String {
        let s = Int(seconds)
        func two(_ n: Int) -> String { n < 10 ? "0\(n)" : "\(n)" }
        if s < 60 { return DurationWords.seconds(s) }
        if s < 3600 { return "\(s / 60)m \(two(s % 60))s" }
        return s < 86400 ? "\(s / 3600)h \(two(s % 3600 / 60))m" : DurationWords.short(seconds)
    }
}

enum TaskWords {
    static func open(_ tasks: [BotTask]) -> String {
        let waiting = tasks.filter { $0.state == .waiting }.count
        let queued = tasks.filter { $0.state == .queued }.count
        var parts: [String] = []
        let working = tasks.count - waiting - queued
        if working > 0 { parts.append(working == 1 ? String(localized: "1 task running") : String(localized: "\(working) tasks running")) }
        if waiting > 0 { parts.append(waiting == 1 ? String(localized: "1 needs you") : String(localized: "\(waiting) need you")) }
        if queued > 0 { parts.append(String(localized: "\(queued) waiting to start")) }
        return parts.joined(separator: " · ")
    }

    static func summary(_ tasks: [BotTask]) -> String {
        let count = { (s: TaskState) in tasks.filter { $0.state == s }.count }
        let open = tasks.filter(\.state.isOpen).count
        if open > 0 {
            let waiting = count(.waiting)
            let base = tasks.count == 1 ? tasks[0].state.label : String(localized: "\(tasks.count - open) of \(tasks.count) finished")
            return waiting > 0 && tasks.count > 1 ? base + " · " + (waiting == 1 ? String(localized: "1 needs you") : String(localized: "\(waiting) need you")) : base
        }
        if tasks.count == 1 { return tasks[0].state.label }
        var parts: [String] = []
        if count(.done) > 0 { parts.append(count(.done) == tasks.count ? String(localized: "All done") : String(localized: "\(count(.done)) done")) }
        if count(.failed) > 0 { parts.append(String(localized: "\(count(.failed)) failed")) }
        if count(.stopped) > 0 { parts.append(String(localized: "\(count(.stopped)) stopped")) }
        return parts.joined(separator: " · ")
    }
}

struct TaskRow: View {
    var task: BotTask
    var showsBot = false
    var lines = 1
    var isSelected = false
    var isBrief = false

    @Environment(\.groupInset) private var groupInset
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @AppStorage(ThreadDisplay.key) private var display = ThreadDisplay()

    var body: some View {
        Button { app.open(task: task) } label: {
            HStack(alignment: .center, spacing: isBrief ? PanelMetrics.rowGap : 10) {
                if isBrief {
                    TaskStateIcon(state: task.state, size: PanelMetrics.rowIcon)
                } else if showsBot, let bot = store.bot(task.botId) {
                    BlobView(avatar: bot.avatar, animated: false).frame(width: 32, height: 32)
                        .overlay(alignment: .bottomTrailing) {
                            TaskStateIcon(state: task.state, size: 16).background(AcornColor.surface, in: Circle()).offset(x: 4, y: 3)
                        }
                } else {
                    TaskStateIcon(state: task.state)
                }
                VStack(alignment: .leading, spacing: 1) {
                    Text(task.title).font(.acornCallout.weight(isBrief ? .medium : .semibold)).foregroundStyle(AcornColor.ink).lineLimit(lines > 1 ? 2 : 1).multilineTextAlignment(.leading)
                    Text(line).font(.acornCaption)
                        .foregroundStyle(task.state == .waiting ? AcornColor.amber : task.state == .failed ? AcornColor.rust : AcornColor.inkSecondary)
                        .lineLimit(lines).multilineTextAlignment(.leading)
                        .contentTransition(.opacity)
                }
                Spacer(minLength: 6)
                VStack(alignment: .trailing, spacing: 1) {
                    TaskClock(task: task).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                    if showsBot, let end = task.finishedAt {
                        TimelineView(.everyMinute) { _ in Text(end.ago()) }.font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                    }
                }
                if !isBrief {
                    Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                        .accessibilityHidden(true)
                }
            }
            .padding(.horizontal, isBrief ? groupInset : 12).padding(.vertical, isBrief ? PanelMetrics.rowRoom : 8)
            .background { Rectangle().fill(isSelected ? AcornColor.accentSoft : .clear) }
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornRow)
        .animation(Motion.quick, value: line)
        .steadyMenu { TaskMenuItems(task: task) }
        .accessibilityLabel("\(task.title), \(task.state.label), \(line)")
        .accessibilityHint("Opens the task")
        .accessibilityIdentifier("task.\(task.id)")
    }

    private var line: String {
        let step = task.line(display.toolCalls)
        guard showsBot, let bot = store.bot(task.botId) else { return step }
        return "\(bot.name.isolated) · \(step)"
    }
}

struct TaskMenuItems: View {
    var task: BotTask
    var inside = false
    var besideMainButton = false
    var onDelete: (() -> Void)?
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    private var now: BotTask? { store.task(task.id) }
    private var latest: BotTask { now ?? task }

    var body: some View { SteadyItems { items } }

    @ViewBuilder private var items: some View {
        if !inside { Button("Open", systemImage: "arrow.up.forward.app") { app.open(task: latest) } }
        Button("Show in Chat", systemImage: "bubble.left") { app.showInChat(latest) }
        if task.result?.isEmpty == false {
            Button("Copy Result", systemImage: "doc.on.doc") { if let result = latest.result { Clipboard.copy(result) } }
        }
        if task.kind == .command {
            Button("Copy Command", systemImage: "terminal") { Clipboard.copy(latest.prompt) }
        }
        if task.state.isOpen {
            if !besideMainButton {
                Divider()
                Button("Stop", systemImage: "stop.fill") {
                    if let now, now.state.isOpen { store.attempt { try await $0.stopTask(now.id) } }
                }
            }
        } else {
            Divider()
            if task.state != .done, !besideMainButton {
                Button("Try Again", systemImage: "arrow.clockwise") {
                    if let now, !now.state.isOpen, now.state != .done { store.attempt { try await $0.retryTask(now.id) } }
                }
            }
            Button("Delete", systemImage: "trash", role: .destructive) {
                guard let now, !now.state.isOpen else { return }
                if let onDelete { onDelete() } else { app.delete(task: now) }
            }
        }
    }
}

extension AcornStore {
    func attempt(_ call: @escaping @MainActor (AcornStore) async throws -> Void) {
        Task {
            do { try await call(self) } catch { report(error) }
        }
    }
}

extension EnvironmentValues {
    @Entry var threadTakesCommands = true
}

extension BotTask {
    func line(_ toolCalls: ThreadDisplay.ToolCalls) -> String {
        guard kind == .agent, state == .running, activity != nil, steps > 0 else { return line }
        switch toolCalls {
        case .steps: return line
        case .line: return steps == 1 ? String(localized: "Working · 1 step") : String(localized: "Working · \(steps) steps")
        case .hidden: return state.label
        }
    }

    var forRows: BotTask {
        var t = self
        t.state = .running
        t.activity = nil
        t.steps = 0
        t.result = nil
        t.error = nil
        t.exitCode = nil
        t.stoppedBy = nil
        t.approvalId = nil
        t.usage = nil
        t.canSteer = nil
        t.startedAt = nil
        t.finishedAt = nil
        t.updatedAt = createdAt
        return t
    }
}

extension AppModel {
    func showTasksOnPhone() {
        #if os(iOS)
        guard !isWide else { return }
        phoneTab = .library
        phoneLibraryPath = NavigationPath([LibraryPage.tasks])
        #endif
    }
}
