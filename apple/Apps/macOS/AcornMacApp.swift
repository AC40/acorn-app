import AppKit
import SwiftUI
import AcornApple
import AcornUI

@main
struct AcornMacApp: App {
    @NSApplicationDelegateAdaptor(MacAppDelegate.self) private var delegate
    @State private var app: AppModel
    @AppStorage(MenuBarItem.key) private var showsMenuBar = true

    init() {
        SpeechCenter.warmUp()
        let app = AppModel()
        MacAppDelegate.app = app
        app.makeComputerExecutor = { store in MacComputer.shared.attach(store) }
        app.botUsingThisMac = { MacComputer.shared.safety.nameOfActiveBot }
        let appleData = AppleDataController.system()
        app.appleData = appleData
        let inUse = MacInUse(appleData)
        inUse.start()
        MacAppDelegate.inUse = inUse
        app.recordings.recorder = AppRecorder()
        let notifier = LocalNotifier(app: app)
        notifier.focusedBotId = { [weak app] in MacAppDelegate.focusedBotId(app) }
        notifier.openLink = { url in MacAppDelegate.open([url]) }
        app.notifier = notifier
        let system = SystemHub()
        system.showInSpotlight = SpotlightIndex.show
        system.start(app: app)
        QuickMessageCenter.shared.start(app: app)
        AppUpdate.shared.start()
        UsageNumbers.shared.start()
        PhoneSetup.shared.keepFresh()
        IntentApp.model = app
        _app = State(initialValue: app)
        MacShortcuts.install(app: app)
    }

    var body: some Scene {
        Window("Acorn", id: "main") {
            AcornRootView()
                .environment(app)
                .environment(app.notifier?.access)
                .acornVoiceMode()
                .acornComputerSettings()
                .mainWindowMinimum()
        }
        .defaultSize(width: 1240, height: 820)
        .windowToolbarStyle(.unified(showsTitle: false))
        .commands { AcornCommands(app: app) }

        WindowGroup("Page", id: PageWindow.id, for: String.self) { $pageId in
            if let pageId {
                PageWindowContent(pageId: pageId)
                    .environment(app)
                    .frame(minWidth: 480, minHeight: 360)
            }
        }
        .defaultSize(width: 820, height: 900)

        WindowGroup("Chat", id: ChatWindow.id, for: String.self) { $chatId in
            if let chatId {
                ChatWindowContent(chatId: chatId)
                    .environment(app)
                    .environment(app.notifier?.access)
                    .acornVoiceMode()
                    .frame(minWidth: 480, minHeight: 400)
            }
        }
        .defaultSize(width: 720, height: 760)
        .windowToolbarStyle(.unified(showsTitle: false))

        Settings {
            MacSettingsView().environment(app)
                .environment(app.notifier?.access)
                .acornComputerSettings()
        }
        .windowResizability(.contentMinSize)

        MenuBarExtra(isInserted: MenuBarItem.inserted($showsMenuBar)) {
            MenuBarContent().environment(app)
        } label: {
            MenuBarLabel().environment(app)
        }
        .menuBarExtraStyle(.window)
    }
}

/// acorn:// links (pair, bot, approval, oauth-done). With a Window, a Settings
/// and a MenuBarExtra scene, SwiftUI does not deliver them to `onOpenURL`
/// reliably on macOS, so the app delegate takes them.
final class MacAppDelegate: NSObject, NSApplicationDelegate {
    @MainActor static var app: AppModel?
    static var inUse: MacInUse?

    func applicationWillFinishLaunching(_ notification: Notification) {
        MainActor.assumeIsolated {
            Self.app?.notifier?.start()
            AppIconSetting.shared.apply()
        }
    }

    func application(_ application: NSApplication, open urls: [URL]) {
        MainActor.assumeIsolated { Self.open(urls) }
    }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        MainActor.assumeIsolated { QuitQuestion.reply(Self.app) }
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows: Bool) -> Bool {
        MainActor.assumeIsolated {
            guard let app = Self.app, app.botOnCall != nil, !sender.windows.contains(where: { Self.isMainWindow($0) && $0.isVisible }) else { return true }
            app.showMainWindow?()
            return false
        }
    }

    @MainActor static func open(_ urls: [URL]) {
        for url in urls { app?.handle(url: url) }
        NSApp.activate()
        for window in NSApp.windows where isMainWindow(window) {
            window.makeKeyAndOrderFront(nil)
        }
    }

    @MainActor static func isMainWindow(_ window: NSWindow) -> Bool {
        window.identifier?.rawValue.hasPrefix("main") == true
    }

    @MainActor static func focusedBotId(_ app: AppModel?) -> String? {
        if let bot = QuickMessageCenter.shared.visibleBotId { return bot }
        guard NSApp.isActive, let key = NSApp.keyWindow, key.isVisible, !key.isMiniaturized else { return nil }
        if let chat = ChatWindow.model(for: key)?.windowChat { return chat }
        guard isMainWindow(key) else { return nil }
        switch app?.selection {
        case .bot(let id)?, .group(let id)?: return id
        default: return nil
        }
    }
}
