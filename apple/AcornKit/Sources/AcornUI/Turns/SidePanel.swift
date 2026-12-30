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
}

struct SidePanel: View {
    var botId: String
    var takesPage = false
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.standsInSidePane) private var standsInPane

    var body: some View {
        if store.bot(botId) != nil {
            let side = store.side(of: botId)
            VStack(spacing: 0) {
                if standsInPane {
                    SidePaneHead(side: side) { app.panel = nil }
                } else {
                    #if os(macOS)
                    if !takesPage { SideHeader(side: side) { app.panel = nil } }
                    #else
                    if app.hasPanel {
                        SideHeader(side: side) { app.panel = nil }
                        RowDivider(inset: 0)
                    }
                    #endif
                }
                ThreadView(side: side, standIn: store.standIn(for: side)).id(botId)
            }
            .background(standsInPane ? Color.clear : AcornColor.canvas)
            #if os(macOS)
            .toolbar { if takesPage { pageToolbar(side) } }
            #endif
            .task(id: botId) { await store.loadSide(botId: botId) }
        } else {
            EmptyStateView(symbol: "questionmark", title: String(localized: "Bot not found"), message: String(localized: "It may have been deleted."))
        }
    }

    #if os(macOS)
    @ToolbarContentBuilder private func pageToolbar(_ side: SideChat) -> some ToolbarContent {
        ToolbarItem(placement: .principal) {
            ToolbarTitle(title: String(localized: "Side Question")) {
                Image(systemName: AppAction.sideQuestion.symbol).foregroundStyle(AcornColor.sky)
            } detail: {
                Text(SideWords.state(side, name: store.bot(side.botId)?.name ?? String(localized: "the bot")))
            }
        }
        if !side.isDraft {
            ToolbarItemGroup(placement: .primaryAction) {
                SideMoveButton(side: side, inBar: true)
                Menu { SideMenuItems(side: side) } label: { Image(systemName: "ellipsis") }
                    .menuIndicator(.hidden).accessibilityLabel("More")
            }
        }
    }
    #endif
}

struct SideHeader: View {
    var side: SideChat
    var onClose: () -> Void
    @Environment(AcornStore.self) private var store

    var body: some View {
        HStack(spacing: 10) {
            IconTile(symbol: AppAction.sideQuestion.symbol, tint: AcornColor.sky)
            VStack(alignment: .leading, spacing: 1) {
                Text("Side Question").font(.acornHeadline).foregroundStyle(AcornColor.ink)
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
            Button(action: onClose) { Image(systemName: "xmark") }
                .buttonStyle(.acornIcon(size: 28))
                .help("Hide. The question stays until you start over")
                .accessibilityLabel("Close")
                .accessibilityIdentifier("side.close")
        }
        .padding(.horizontal, 14).padding(.vertical, 10)
    }
}

struct SidePaneHead: View {
    var side: SideChat
    var onClose: () -> Void
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    var body: some View {
        PaneHead(closes: "side.close", onLeave: onClose) {
            VStack(alignment: .leading, spacing: 2) {
                Text("Side Question").font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1)
                Text(SideWords.state(side, name: store.bot(side.botId)?.name ?? String(localized: "the bot")))
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
            }
        } controls: {
            if !side.isDraft {
                Button { app.moveSide(side) } label: { Image(systemName: "arrow.turn.up.left") }
                    .buttonStyle(.acornIcon(size: PanelMetrics.control))
                    .disabled(side.status.state.isBusy)
                    .help("Put the question and the answer into the chat, so that the bot goes on from them")
                    .accessibilityLabel("Move to Chat")
                    .accessibilityIdentifier("side.move")
                Menu { SideMenuItems(side: side) } label: { Image(systemName: "ellipsis") }
                    .menuStyle(.button).buttonStyle(.acornIcon(size: PanelMetrics.control)).menuIndicator(.hidden).fixedSize().fingerMenu()
                    .accessibilityLabel("More")
                    .accessibilityIdentifier("side.menu")
            }
        }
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
    var inBar = false
    @Environment(AppModel.self) private var app

    var body: some View {
        if !side.isDraft {
            button
                .disabled(side.status.state.isBusy)
                .help("Put the question and the answer into the chat, so that the bot goes on from them")
                .accessibilityIdentifier("side.move")
        }
    }

    @ViewBuilder private var button: some View {
        #if os(macOS)
        if inBar {
            Button { app.moveSide(side) } label: { Label("Move to Chat", systemImage: "arrow.turn.up.left").clickableWhereItsBarButtonLightsUp() }
                .accessibilityLabel("Move to Chat")
        } else {
            words
        }
        #else
        words
        #endif
    }

    private var words: some View {
        Button("Move to Chat") { app.moveSide(side) }
            .buttonStyle(.acornSecondary(small: true))
            .fixedSize()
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
