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
                PageHeader(String(localized: "Tasks"), String(localized: "Work that runs beside a chat. A bot starts tasks for long jobs, and you can start one yourself.")) {
                    if !ended.isEmpty { clearButton(ended).buttonStyle(.acornSecondary(small: true)) }
                }
                if store.tasks.isEmpty {
                    empty
                } else {
                    section(String(localized: "Needs you"), needs)
                    section(String(localized: "Running"), running)
                    section(String(localized: "Finished"), ended)
                }
            }
            .padding(.horizontal, PageMetrics.horizontal)
            .padding(.vertical, PageMetrics.vertical)
            .frame(maxWidth: 760)
            .frame(maxWidth: .infinity, alignment: Alignment(horizontal: PageMetrics.side, vertical: .center))
            .animation(Motion.standard, value: store.tasks.map(\.state))
        }
        .background(AcornColor.page)
        .refreshable { await store.refreshTasks() }
        .task { await store.refreshTasks() }
        .navigationTitle("Tasks")
        #if os(iOS)
        .toolbar {
            if !ended.isEmpty { ToolbarItem(placement: .primaryAction) { clearButton(ended) } }
        }
        #endif
    }

    private func clearButton(_ ended: [BotTask]) -> some View {
        Button("Clear Finished") { confirmsClear = true }.accessibilityIdentifier("tasks.clear")
            .confirmationDialog(ended.count == 1 ? "Delete 1 finished task?" : "Delete \(ended.count) finished tasks?", isPresented: $confirmsClear, titleVisibility: .visible) {
                Button("Delete", role: .destructive) { store.attempt { try await $0.deleteTasks(ended.map(\.id)) } }
            } message: {
                Text("Their conversations are deleted too. What the bots told you in their chats stays.")
            }
    }

    private var empty: some View {
        EmptyStateView(symbol: "square.stack.3d.up", title: String(localized: "No tasks yet"),
                       message: String(localized: "Ask a bot for something long, such as comparing five hotels. It decides what to run beside the chat, and you can go on chatting while it works.")) {
            if let bot = store.bots.first {
                Button("Write to \(bot.name)") {
                    app.open(bot: bot.id)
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
                Text(title).acornSectionLabel().padding(.leading, PageMetrics.labelInset)
                LazyVStack(spacing: 0) {
                    ForEach(Array(tasks.enumerated()), id: \.element.id) { i, task in
                        if i > 0 { RowDivider(inset: 54) }
                        TaskRow(task: task, showsBot: true, isSelected: app.openTask == task.id)
                    }
                }
                .acornGroup()
            }
        }
    }
}
