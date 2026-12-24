import SwiftUI

extension EnvironmentValues {
    /// The side chat whose thread is shown, nil elsewhere.
    @Entry var threadSide: SideChat? = nil
}

extension SideChat {
    /// Without the status: a row must not be drawn again while the bot works.
    var forRows: SideChat {
        var s = self
        s.status = BotStatus(state: .idle)
        return s
    }
}

/// What the window's side panel shows in place of the details.
enum PanelContent: Hashable {
    case task(String), side(String)
}

extension AppModel {
    var panel: PanelContent? {
        if let openSide { .side(openSide) } else { openTask.map { .task($0) } }
    }
}

struct PanelView: View {
    var content: PanelContent
    /// In place of the chat: "Back" instead of a close button.
    var takesPage = false

    var body: some View {
        switch content {
        case .task(let id): TaskPanel(taskId: id, takesPage: takesPage)
        case .side(let id): SidePanel(botId: id, takesPage: takesPage)
        }
    }

    var title: String {
        switch content {
        case .task: "Background task"
        case .side: "Side question"
        }
    }
}

/// A question beside the chat: it knows what the chat knows, disturbs
/// nothing, and leaves nothing there unless the user moves it.
struct SidePanel: View {
    var botId: String
    var takesPage = false
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    /// The sheet of the iPhone has a title bar of its own.
    private var hasHeader: Bool {
        #if os(macOS)
        true
        #else
        app.hasPanel
        #endif
    }

    var body: some View {
        if store.bot(botId) != nil {
            let side = store.side(of: botId)
            VStack(spacing: 0) {
                if hasHeader {
                SideHeader(side: side, takesPage: takesPage) { app.openSide = nil }
                RowDivider(inset: 0)
                }
                // The bot's id, not the thread's: the view stays the same
                // when the first question turns the draft into a real thread.
                ThreadView(side: side, standIn: store.standIn(for: side)).id(botId)
            }
            .background(AcornColor.canvas)
            .task(id: botId) { await store.loadSide(botId: botId) }
        } else {
            EmptyStateView(symbol: "questionmark", title: "Bot not found", message: "It may have been deleted.")
        }
    }
}

/// Title, what the bot is doing, and what can be done with the question.
struct SideHeader: View {
    var side: SideChat
    var takesPage: Bool
    var onClose: () -> Void
    @Environment(AcornStore.self) private var store

    var body: some View {
        HStack(spacing: 10) {
            if takesPage {
                Button(action: onClose) { Image(systemName: "chevron.left") }
                    .buttonStyle(.acornIcon(size: 28))
                    .help("Back to the chat")
                    .accessibilityLabel("Back")
                    .accessibilityIdentifier("side.close")
            }
            IconTile(symbol: AppAction.sideQuestion.symbol, tint: AcornColor.sky)
            VStack(alignment: .leading, spacing: 1) {
                Text("Side question").font(.acornHeadline).foregroundStyle(AcornColor.ink)
                Text(SideWords.state(side, name: store.bot(side.botId)?.name ?? "the bot"))
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
            }
            Spacer(minLength: 4)
            SideMoveButton(side: side)
            if !side.isDraft {
                Menu { SideMenuItems(side: side) } label: { Image(systemName: "ellipsis") }
                    .menuStyle(.button).buttonStyle(.acornIcon(size: 28)).menuIndicator(.hidden).fixedSize()
                    .accessibilityLabel("More")
                    .accessibilityIdentifier("side.menu")
            }
            if !takesPage {
                Button(action: onClose) { Image(systemName: "xmark") }
                    .buttonStyle(.acornIcon(size: 28))
                    .help("Hide. The question stays until you start over")
                    .accessibilityLabel("Close")
                    .accessibilityIdentifier("side.close")
            }
        }
        .padding(.horizontal, 14).padding(.vertical, 10)
    }
}

enum SideWords {
    static func state(_ side: SideChat, name: String) -> String {
        if side.isDraft { return "Not in the chat with \(name)" }
        return side.status.state.isBusy ? side.status.detail ?? "\(name) is answering" : "Only here"
    }
}

private struct SideMoveButton: View {
    var side: SideChat
    @Environment(AppModel.self) private var app

    var body: some View {
        if !side.isDraft {
            Button("Move to Chat") { app.moveSide(side) }
                .buttonStyle(.acornSecondary(small: true))
                .fixedSize()
                .disabled(side.status.state.isBusy)
                .help("Put the question and the answer into the chat, so that the bot goes on from them")
                .accessibilityIdentifier("side.move")
        }
    }
}

struct SideMenuItems: View {
    var side: SideChat
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    var body: some View {
        Button("Move to Chat", systemImage: "arrow.turn.up.left") { app.moveSide(side) }.disabled(side.status.state.isBusy)
        Button("Start Over", systemImage: "arrow.counterclockwise", role: .destructive) { store.attempt { try await $0.closeSide(side) } }
    }
}

/// The top of a side chat.
struct SideIntro: View {
    var side: SideChat
    @Environment(AcornStore.self) private var store

    var body: some View {
        let name = store.bot(side.botId)?.name ?? "The bot"
        VStack(spacing: 8) {
            if let bot = store.bot(side.botId) {
                BlobView(avatar: bot.avatar, mood: .idle, animated: false).frame(width: 52, height: 52)
            }
            Text("Ask \(name) on the side").font(.acornDisplay(20)).foregroundStyle(AcornColor.ink).multilineTextAlignment(.center)
            Text("\(name) knows what was said in the chat. Running work goes on, and nothing you ask here gets into the chat until you move it there.")
                .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: 340)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 24)
    }
}

/// Above a message that came into the chat from a side question.
struct SideCaption: View {
    var body: some View {
        Label("Asked on the side", systemImage: AppAction.sideQuestion.symbol)
            .font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
    }
}

extension Item {
    var isFromSide: Bool { data?["side"].map { !$0.isNull } ?? false }
}

/// The side question as a sheet: on the iPhone, and in a chat's own window.
struct SideSheet: ViewModifier {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    private struct Shown: Identifiable { var id: String }

    /// An iPad with room shows the question beside the chat.
    private var isBeside: Bool {
        #if os(macOS)
        false
        #else
        app.hasPanel
        #endif
    }

    func body(content: Content) -> some View {
        content.sheet(item: Binding(get: { isBeside ? nil : app.openSide.map(Shown.init) }, set: { app.openSide = $0?.id })) { shown in
            Group {
                #if os(macOS)
                SidePanel(botId: shown.id).frame(width: 480, height: 560)
                #else
                phone(shown.id)
                #endif
            }
            .environment(store).environment(app)
        }
    }

    #if os(iOS)
    private func phone(_ botId: String) -> some View {
        let side = store.side(of: botId)
        return NavigationStack {
            SidePanel(botId: botId)
                .navigationTitle("Side Question")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("Done") { app.openSide = nil }.accessibilityIdentifier("side.close") }
                    if !side.isDraft {
                        ToolbarItem(placement: .primaryAction) {
                            Menu { SideMenuItems(side: side) } label: { Image(systemName: "ellipsis") }
                                .accessibilityLabel("More")
                                .accessibilityIdentifier("side.menu")
                        }
                    }
                }
        }
        .presentationDetents([.large])
    }
    #endif
}
