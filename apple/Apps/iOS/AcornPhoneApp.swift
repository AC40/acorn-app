import SwiftUI
import BackgroundTasks
import UIKit
import AcornApple
import AcornUI

@main
struct AcornPhoneApp: App {
    @State private var app: AppModel
    private let apple = AppleDataController.system()
    @Environment(\.scenePhase) private var phase

    init() {
        if ProcessInfo.processInfo.arguments.contains("--uitest-reset") {
            AppModel.forgetAllAccounts()
        }
        let app = AppModel()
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
            let system = SystemHub()
            system.showInSpotlight = SpotlightIndex.show
            system.start(app: app)
            app.recordings.recorder = AppRecorder()
            UsageNumbers.shared.start()
            AppUpdate.shared.start()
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
            if now == .background {
                apple.setAwake(false)
                BackgroundRefresh.plan()
            } else if now == .active { apple.setAwake(true) }
        }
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
