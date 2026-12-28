import SwiftUI

setvbuf(stdout, nil, _IOLBF, 0)

#if os(macOS)
import AppKit

let app = NSApplication.shared
app.setActivationPolicy(.accessory)
let activity = ProcessInfo.processInfo.beginActivity(options: [.userInitiated, .latencyCritical], reason: "timing")
pthread_set_qos_class_self_np(QOS_CLASS_USER_INTERACTIVE, 0)
Task { @MainActor in
    await Actions.run()
    print(NSApp.isActive ? "NOTE the bench became active" : "PASS the user's app stayed in front")
    exit(Actions.failures == 0 ? 0 : 1)
}
app.run()
#else
import UIKit

final class SceneDelegate: UIResponder, UIWindowSceneDelegate {
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        guard let scene = scene as? UIWindowScene else { return }
        Stage.window = UIWindow(windowScene: scene)
        Task { @MainActor in
            freopen(FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0].appendingPathComponent("bench.txt").path, "w", stdout)
            setvbuf(stdout, nil, _IOLBF, 0)
            await Actions.run()
        }
    }
}

final class AppDelegate: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let c = UISceneConfiguration(name: nil, sessionRole: session.role)
        c.delegateClass = SceneDelegate.self
        return c
    }
}

UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(AppDelegate.self))
#endif
