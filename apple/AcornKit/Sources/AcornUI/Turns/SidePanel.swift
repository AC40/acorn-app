import SwiftUI

extension SideChat {
    var forRows: SideChat {
        var s = self
        s.status = BotStatus(state: .idle)
        return s
    }
}

public enum PanelContent: Hashable, Sendable {
    case task(String), side(String)
}

struct PanelView: View {
    var content: PanelContent
    var takesPage = false

    var body: some View {
        switch content {
        case .task(let id): TaskPanel(taskId: id, takesPage: takesPage)
        case .side(let id): SidePanel(botId: id, takesPage: takesPage)
        }
    }

    var title: String {
        switch content {
        case .task: String(localized: "Background task")
        case .side: String(localized: "Side question")
        }
    }
}

struct SidePanel: View {
    var botId: String
    var takesPage = false
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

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
                SideHeader(side: side, takesPage: takesPage) { app.panel = nil }
                RowDivider(inset: 0)
                }
                ThreadView(side: side, standIn: store.standIn(for: side)).id(botId)
            }
            .background(AcornColor.canvas)
            .task(id: botId) { await store.loadSide(botId: botId) }
        } else {
            EmptyStateView(symbol: "questionmark", title: String(localized: "Bot not found"), message: String(localized: "It may have been deleted."))
        }
    }
}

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
                Text(SideWords.state(side, name: store.bot(side.botId)?.name ?? String(localized: "the bot")))
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
            }
            Spacer(minLength: 4)
            SideMoveButton(side: side)
            if !side.isDraft {
                Menu { SideMenuItems(side: side) } label: { Image(systemName: "ellipsis") }
                    .menuStyle(.button).buttonStyle(.acornIcon(size: 28)).menuIndicator(.hidden).fixedSize().fingerMenu()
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
        if side.isDraft { return String(localized: "Not in the chat with \(name)") }
        return side.status.state.isBusy ? side.status.detail ?? String(localized: "\(name) is answering") : String(localized: "Only here")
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

struct SideIntro: View {
    var side: SideChat
    @Environment(AcornStore.self) private var store

    var body: some View {
        let name = store.bot(side.botId)?.name ?? String(localized: "The bot")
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

struct SideCaption: View {
    var body: some View {
        Label("Asked on the side", systemImage: AppAction.sideQuestion.symbol)
            .font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
    }
}

struct SideSheet: ViewModifier {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    private struct Shown: Identifiable { var id: String }
    private var shown: Shown? { if case .side(let botId)? = app.panel { Shown(id: botId) } else { nil } }

    private var isBeside: Bool {
        #if os(macOS)
        false
        #else
        app.hasPanel
        #endif
    }

    func body(content: Content) -> some View {
        content.sheet(item: Binding(get: { isBeside ? nil : shown }, set: { if $0 == nil, shown != nil { app.panel = nil } })) { shown in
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
                    ToolbarItem(placement: .cancellationAction) { Button("Done") { app.panel = nil }.accessibilityIdentifier("side.close") }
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
