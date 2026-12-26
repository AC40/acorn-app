import SwiftUI
import AcornKit

// Small pieces that every view of a background task shares: the sign of its
// state, its time, its row, its actions.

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

/// The state as a round sign: a turning ring while it works, else a symbol.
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

/// How long the task has worked; it counts while the task is open.
struct TaskClock: View {
    var task: BotTask

    var body: some View {
        if task.startedAt != nil {
            if task.finishedAt == nil && task.state.isOpen {
                TimelineView(.periodic(from: .now, by: 1)) { t in text(t.date) }
            } else {
                // It stands still, so it needs no even width: "1m", not "1m 00s".
                Text(DurationWords.short((task.duration(now: task.finishedAt ?? task.updatedAt) ?? 0).rounded(.down))).monospacedDigit()
            }
        }
    }

    private func text(_ now: Date) -> some View {
        Text(Self.format(task.duration(now: now) ?? 0)).monospacedDigit()
    }

    /// "8s", "3m 05s", "1h 20m".
    static func format(_ seconds: TimeInterval) -> String {
        let s = Int(seconds)
        func two(_ n: Int) -> String { n < 10 ? "0\(n)" : "\(n)" }
        if s < 60 { return DurationWords.seconds(s) }
        if s < 3600 { return "\(s / 60)m \(two(s % 60))s" }
        return s < 86400 ? "\(s / 3600)h \(two(s % 3600 / 60))m" : DurationWords.short(seconds)
    }
}

/// "2 of 3 done", "3 tasks running", "1 needs you": the words for several tasks.
enum TaskWords {
    /// For the line above the message field and the lists of bots.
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

    /// For a card: what became of its tasks.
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

/// One task in a card, the strip or a list. A click opens it.
struct TaskRow: View {
    var task: BotTask
    /// The bot's face instead of only the state (lists over all bots).
    var showsBot = false
    var lines = 1
    var isSelected = false

    /// "just now", "26m ago", "Dec 3".
    static func ended(_ date: Date) -> String {
        let s = -date.timeIntervalSinceNow
        if s < 45 { return String(localized: "just now") }
        return s < 3600 || s < 86400 && Calendar.current.isDateInToday(date) ? String(localized: "\(date.shortRelative) ago") : date.shortRelative
    }
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    var body: some View {
        Button { app.open(task: task) } label: {
            HStack(alignment: .center, spacing: 10) {
                if showsBot, let bot = store.bot(task.botId) {
                    BlobView(avatar: bot.avatar, animated: false).frame(width: 32, height: 32)
                        .overlay(alignment: .bottomTrailing) {
                            TaskStateIcon(state: task.state, size: 16).background(AcornColor.surface, in: Circle()).offset(x: 4, y: 3)
                        }
                } else {
                    TaskStateIcon(state: task.state)
                }
                VStack(alignment: .leading, spacing: 1) {
                    Text(task.title).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(lines > 1 ? 2 : 1).multilineTextAlignment(.leading)
                    Text(line).font(.acornCaption)
                        .foregroundStyle(task.state == .waiting ? AcornColor.amber : task.state == .failed ? AcornColor.rust : AcornColor.inkSecondary)
                        .lineLimit(lines).multilineTextAlignment(.leading)
                        .contentTransition(.opacity)
                }
                Spacer(minLength: 6)
                VStack(alignment: .trailing, spacing: 1) {
                    TaskClock(task: task).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                    if showsBot, let end = task.finishedAt {
                        // "1h 56m" above is how long it took.
                        TimelineView(.everyMinute) { _ in Text(Self.ended(end)) }.font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                    }
                }
                Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                    .accessibilityHidden(true)
            }
            .padding(.horizontal, 12).padding(.vertical, 8)
            .background { Rectangle().fill(isSelected ? AcornColor.accentSoft : .clear) }
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornRow)
        .animation(Motion.quick, value: task.line)
        .contextMenu { TaskMenuItems(task: task) }
        // On the button itself: an element of its own around it was read twice.
        .accessibilityLabel("\(task.title), \(task.state.label), \(line)")
        .accessibilityHint("Opens the task")
        .accessibilityIdentifier("task.\(task.id)")
    }

    private var line: String {
        guard showsBot, let bot = store.bot(task.botId) else { return task.line }
        return "\(bot.name.isolated) · \(task.line)"
    }
}

/// What can be done with a task: its context menu and its "…" menu.
struct TaskMenuItems: View {
    var task: BotTask
    /// In the task's own view: no "Open".
    var inside = false
    var onDelete: (() -> Void)?
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    var body: some View {
        if !inside { Button("Open", systemImage: "arrow.up.forward.app") { app.open(task: task) } }
        Button("Show in Chat", systemImage: "bubble.left") { app.showInChat(task) }
        if let result = task.result, !result.isEmpty {
            Button("Copy Result", systemImage: "doc.on.doc") { Clipboard.copy(result) }
        }
        if task.kind == .command {
            Button("Copy Command", systemImage: "terminal") { Clipboard.copy(task.prompt) }
        }
        Divider()
        if task.state.isOpen {
            Button("Stop", systemImage: "stop.fill") { store.attempt { try await $0.stopTask(task.id) } }
        } else {
            if task.state != .done {
                Button("Try Again", systemImage: "arrow.clockwise") { store.attempt { try await $0.retryTask(task.id) } }
            }
            Button("Delete", systemImage: "trash", role: .destructive) {
                if let onDelete { onDelete() } else { app.delete(task: task) }
            }
        }
    }
}

extension AcornStore {
    /// Runs a call and shows its error in the window's error toast.
    func attempt(_ call: @escaping @MainActor (AcornStore) async throws -> Void) {
        Task {
            do { try await call(self) } catch { report(error) }
        }
    }
}

extension EnvironmentValues {
    /// False in a thread that shows beside another one.
    @Entry var threadTakesCommands = true
}

extension BotTask {
    /// The task as thread rows need it, without what changes while it works:
    /// a new activity must not draw every row again.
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
    /// "All" in a bot's page on the iPhone: the Tasks page of the Library.
    func showTasksOnPhone() {
        #if os(iOS)
        guard !isWide else { return }
        phoneTab = .library
        phoneLibraryPath = NavigationPath([LibraryPage.tasks])
        #endif
    }
}
