import SwiftUI
import AcornKit

/// All background tasks of all bots: the open ones first, then the ended.
struct TasksView: View {
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var confirmsClear = false

    var body: some View {
        let needs = store.tasks.filter { $0.state == .waiting }
        let running = store.tasks.filter { $0.state == .running || $0.state == .queued }
        let ended = store.tasks.filter { !$0.state.isOpen }
        ScrollView {
            VStack(alignment: .leading, spacing: PageMetrics.spacing) {
                PageHeader("Tasks", "Work that runs beside a chat. A bot starts tasks for long jobs, and you can start one yourself.") {
                    if !ended.isEmpty { clearButton.buttonStyle(.acornSecondary(small: true)) }
                }
                if !store.tasksSupported {
                    EmptyStateView(symbol: "arrow.up.circle", title: "Your server is older than this app",
                                   message: "Update the Acorn server to run tasks in the background.")
                        .frame(minHeight: 300)
                } else if store.tasks.isEmpty {
                    empty
                } else {
                    section("Needs you", needs)
                    section("Running", running)
                    section("Finished", ended)
                }
            }
            .padding(.horizontal, PageMetrics.horizontal)
            .padding(.vertical, PageMetrics.vertical)
            .frame(maxWidth: 760)
            .frame(maxWidth: .infinity)
            .animation(Motion.gentle(Motion.standard), value: store.tasks.map(\.state))
        }
        .background(AcornColor.canvas)
        .refreshable { await store.refreshTasks() }
        .task { await store.refreshTasks() }
        .navigationTitle("Tasks")
        #if os(iOS)
        .toolbar {
            if !ended.isEmpty { ToolbarItem(placement: .primaryAction) { clearButton } }
        }
        #endif
        .confirmationDialog("Delete \(ended.count) finished task\(ended.count == 1 ? "" : "s")?", isPresented: $confirmsClear, titleVisibility: .visible) {
            Button("Delete", role: .destructive) { store.attempt { s in for t in ended { try await s.deleteTask(t.id) } } }
        } message: {
            Text("Their conversations are deleted too. What the bots told you in their chats stays.")
        }
    }

    private var clearButton: some View {
        Button("Clear Finished") { confirmsClear = true }.accessibilityIdentifier("tasks.clear")
    }

    private var empty: some View {
        EmptyStateView(symbol: "square.stack.3d.up", title: "No tasks yet",
                       message: "Ask a bot for something long, such as “compare these five hotels in the background”, or type a message and choose Run in Background. You can go on chatting while it works.") {
            if let bot = store.bots.first {
                Button("Write to \(bot.name)") {
                    app.open(bot: bot.id)
                    app.composerTypeAhead = "/background "
                    app.composerFocusToken += 1
                }
                .buttonStyle(.acornPrimary(small: true))
            }
        }
        .frame(minHeight: 320)
    }

    @ViewBuilder private func section(_ title: String, _ tasks: [BotTask]) -> some View {
        if !tasks.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                Text(title).acornSectionLabel().padding(.leading, 4)
                LazyVStack(spacing: 0) {
                    ForEach(Array(tasks.enumerated()), id: \.element.id) { i, task in
                        if i > 0 { RowDivider(inset: 54) }
                        TaskRow(task: task, showsBot: true, isSelected: app.openTask == task.id)
                    }
                }
                .acornClipped()
                .background(AcornColor.surface, in: RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
            }
        }
    }
}
