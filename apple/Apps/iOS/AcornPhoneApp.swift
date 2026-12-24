import SwiftUI
import BackgroundTasks
import UIKit
import AcornApple
import AcornUI

@main
struct AcornPhoneApp: App {
    @State private var app: AppModel
    /// Calendar, contacts, … of this iPhone for bots.
    private let apple = AppleDataController.system()
    @Environment(\.scenePhase) private var phase

    init() {
        // UI tests start signed out. This only forgets saved servers; there is no demo mode.
        if ProcessInfo.processInfo.arguments.contains("--uitest-reset") {
            AppModel.forgetAllAccounts()
        }
        let app = AppModel()
        // System notifications while the app runs and is connected (there is
        // no server push yet). Not in UI or unit tests: the permission
        // question would cover the screen.
        let testing = ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil
            || ProcessInfo.processInfo.arguments.contains { $0.hasPrefix("--uitest") }
        if !testing {
            let notifier = LocalNotifier(app: app)
            notifier.focusedBotId = { [weak app] in
                guard let app, UIApplication.shared.applicationState == .active else { return nil }
                return app.chatOnScreen
            }
            app.notifier = notifier
            notifier.start()
        }
        if !testing || ProcessInfo.processInfo.arguments.contains("--uitest-system") {
            let system = SystemHub()
            system.indexForSpotlight = SpotlightIndex.update
            system.start(app: app)
        }
        if !testing {
            app.recordings.recorder = AppRecorder()
            UsageNumbers.shared.start()
        }
        IntentApp.model = app
        app.appleData = apple
        apple.onBusy = AnswerTime.shared.set
        _app = State(initialValue: app)
    }

    var body: some Scene {
        WindowGroup {
            AcornRootView()
                .environment(app)
                .environment(app.notifier?.access)
                .acornVoiceMode()
        }
        .commands { AcornCommands(app: app) }
        .onChange(of: phase) { _, now in
            // iOS stops the app some seconds after it leaves the screen. The
            // server must know, so that a bot says "open Acorn" at once.
            if now == .background {
                apple.setAwake(false)
                BackgroundRefresh.plan()
            } else if now == .active { apple.setAwake(true) }
        }
        // iOS wakes Acorn now and then, when it likes: shared things go out,
        // and the widgets and the Live Activity get the latest.
        .backgroundTask(.appRefresh(BackgroundRefresh.id)) {
            await BackgroundRefresh.plan()
            await app.system?.refreshInBackground()
        }
    }
}

@MainActor enum BackgroundRefresh {
    nonisolated static let id = "app.acorn.ios.refresh"

    static func plan() {
        let r = BGAppRefreshTaskRequest(identifier: id)
        r.earliestBeginDate = Date().addingTimeInterval(10 * 60)
        try? BGTaskScheduler.shared.submit(r)
    }
}

/// Lets a request that already runs finish when the app leaves the screen.
@MainActor private final class AnswerTime {
    static let shared = AnswerTime()
    private var task = UIBackgroundTaskIdentifier.invalid

    func set(_ busy: Bool) {
        if busy, task == .invalid {
            task = UIApplication.shared.beginBackgroundTask { AnswerTime.shared.set(false) }
        } else if !busy, task != .invalid {
            UIApplication.shared.endBackgroundTask(task)
            task = .invalid
        }
    }
}
