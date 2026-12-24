import AppKit
import SwiftUI
import AcornApple
import AcornUI

@main
struct AcornMacApp: App {
    @NSApplicationDelegateAdaptor(MacAppDelegate.self) private var delegate
    @State private var app: AppModel

    init() {
        let app = AppModel()
        MacAppDelegate.app = app
        // "Let bots use this Mac" (AcornComputer) serves computer requests for the active server.
        app.makeComputerExecutor = { store in MacComputer.shared.attach(store) }
        // System notifications while the app runs (Settings › Notifications).
        // Started in applicationWillFinishLaunching; not in unit tests.
        if !MacAppDelegate.isTesting {
            let appleData = AppleDataController.system()
            app.appleData = appleData
            // Nobody at this Mac: bots reach the user in Telegram instead.
            let inUse = MacInUse(appleData)
            inUse.start()
            MacAppDelegate.inUse = inUse
            app.recordings.recorder = AppRecorder()
            let notifier = LocalNotifier(app: app)
            notifier.focusedBotId = { [weak app] in MacAppDelegate.focusedBotId(app) }
            notifier.openLink = { url in MacAppDelegate.open([url]) }
            app.notifier = notifier
            let system = SystemHub()
            system.indexForSpotlight = SpotlightIndex.update
            system.start(app: app)
            // The key for a quick message from any app. Not under a test driver:
            // a test takes no key away from the person at this Mac.
            if ProcessInfo.processInfo.environment["ACORN_DRIVER_DIR"] == nil {
                QuickMessageCenter.shared.start(app: app)
                // A new version, and the iPhone app this Mac installed.
                AppUpdate.shared.start()
                UsageNumbers.shared.start()
                PhoneSetup.shared.keepFresh()
            }
        }
        IntentApp.model = app
        _app = State(initialValue: app)
        MacShortcuts.install(app: app)
        #if DEBUG || ACORN_DRIVER
        UIDriver.startIfRequested()
        #endif
    }

    var body: some Scene {
        Window("Acorn", id: "main") {
            AcornRootView()
                .environment(app)
                .environment(app.notifier?.access)
                .acornVoiceMode()
                .acornComputerSettings()
                .frame(minWidth: 640, minHeight: 480)
        }
        .defaultSize(width: 1240, height: 820)
        .windowToolbarStyle(.unified(showsTitle: false))
        .commands { AcornCommands(app: app) }

        // A page in a window of its own ("Open in New Window", ⌘-click).
        WindowGroup("Page", id: PageWindow.id, for: String.self) { $pageId in
            if let pageId {
                PageWindowContent(pageId: pageId)
                    .environment(app)
                    .frame(minWidth: 480, minHeight: 360)
            }
        }
        .defaultSize(width: 820, height: 900)

        // One bot or group in a window of its own.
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

        MenuBarExtra {
            MenuBarContent().environment(app)
                .acornVoiceMode()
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

    static let isTesting = ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil

    func applicationWillFinishLaunching(_ notification: Notification) {
        // The notification delegate must be in place before launch ends, so
        // that a click on a notification that launched the app arrives.
        MainActor.assumeIsolated { Self.app?.notifier?.start() }
    }

    func application(_ application: NSApplication, open urls: [URL]) {
        MainActor.assumeIsolated { Self.open(urls) }
    }

    @MainActor static func open(_ urls: [URL]) {
        for url in urls { app?.handle(url: url) }
        NSApp.activate()
        for window in NSApp.windows where isMainWindow(window) {
            window.makeKeyAndOrderFront(nil)
        }
    }

    @MainActor static func isMainWindow(_ window: NSWindow) -> Bool {
        window.identifier?.rawValue.hasPrefix("main") == true || window.title == "Acorn"
    }

    /// The bot or group whose thread the user is looking at: Acorn is the
    /// active app and the window in front shows that chat.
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
