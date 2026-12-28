#if os(macOS)
import AppKit
import SwiftUI

public enum ChatWindow {
    public static let id = "chat"

    private static let models = NSMapTable<NSWindow, AppModel>.weakToWeakObjects()

    static func register(_ window: NSWindow, _ model: AppModel) { models.setObject(model, forKey: window) }

    public static func model(for window: NSWindow?) -> AppModel? { window.flatMap { models.object(forKey: $0) } }

    static func front(_ app: AppModel) -> AppModel { model(for: NSApp.keyWindow) ?? app }
}

public struct ChatWindowContent: View {
    var chatId: String
    @Environment(AppModel.self) private var app

    public init(chatId: String) { self.chatId = chatId }

    public var body: some View {
        if let store = app.store, !app.isOnboarding {
            ChatWindowBody(chatId: chatId, parent: app)
                .environment(store)
                .id(store.account.id)
        } else {
            EmptyStateView(symbol: "bubble.left", title: String(localized: "Not connected"), message: String(localized: "Open Acorn and connect to your server."))
                .acornThemed(window: true)
        }
    }
}

private struct ChatWindowBody: View {
    var chatId: String
    @State private var model: AppModel
    @State private var size = CGSize(width: 720, height: 760)
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @AppStorage("appearance") private var appearance: AppearanceMode = .system

    init(chatId: String, parent: AppModel) {
        self.chatId = chatId
        _model = State(initialValue: AppModel(window: chatId, of: parent))
    }

    var body: some View {
        @Bindable var model = model
        MainChrome {
            if let chat = store.chat(chatId) {
                MacChatPage(chat: chat)
            } else if store.hasLoaded {
                ChatNotFound()
            } else {
                SkeletonRows(count: 4).padding(24).frame(maxHeight: .infinity, alignment: .top)
            }
        }
        .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
        .toolbar(removing: .title)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .acornWindowBackground()
        .background { WindowSizeReader { size = $0 } }
        .background { WindowRegister(model: model) }
        .overlay(alignment: .bottom) { NoticeToast() }
        .undoToasts(bottom: 92)
        .chatSheets()
        .modifier(SideSheet())
        .sheet(item: $model.botSettings) { req in
            BotSettingsView(botId: req.botId, section: req.section).id(req.botId).environment(store).environment(model).environment(\.macWindowSize, size)
        }
        .sheet(item: $model.editGroup) { req in GroupEditor(groupId: req.groupId).environment(store).environment(model).environment(\.macWindowSize, size) }
        .renameDialog()
        .publishesMenuState(model)
        .environment(model)
        .acornThemed()
        .preferredColorScheme(appearance.colorScheme)
        .onChange(of: store.chat(chatId) == nil) { _, gone in if gone, store.hasLoaded { dismiss() } }
        .onChange(of: store.chat(chatId) != nil, initial: true) { _, there in
            if there, model.selection == nil { model.adoptWindowChat() }
        }
    }
}

private struct WindowRegister: NSViewRepresentable {
    var model: AppModel

    func makeNSView(context: Context) -> Probe {
        let view = Probe()
        view.model = model
        return view
    }

    func updateNSView(_ view: Probe, context: Context) {
        view.model = model
        view.register()
    }

    final class Probe: NSView {
        weak var model: AppModel?
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            register()
        }

        func register() { if let window, let model { ChatWindow.register(window, model) } }
    }
}
#endif
