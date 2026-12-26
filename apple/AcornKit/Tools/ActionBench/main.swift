// Timing of the 24 most common actions on the real views: how long until the
// first right frame, and what the main thread computed for it. No network and
// no server: `BenchHome` answers from memory, each answer after 40 ms.
//
//   Mac:    swift build -c release --product ActionBench && .build/release/ActionBench
//   iPhone: apple/Tools/action-bench.sh phone <simulator>   (see there)
//
// Env: BENCH_ROUNDS (7), BENCH_ONLY ("open,approve": names with these words), BENCH_LATENCY_MS (40).
// A simulator reads them from a file (BenchSettings.swift).
// An action whose result does not come on screen prints FAIL, and the run ends with an error.
// A frame here is layout and drawing on the main thread. Not in it: the work
// of the window server, and the movement of a page that slides in.
import SwiftUI

setvbuf(stdout, nil, _IOLBF, 0)

#if os(macOS)
import AppKit

let app = NSApplication.shared
app.setActivationPolicy(.accessory)
// As fast as the app in front: else the system naps this one or puts it on the slow cores.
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
            // The words go to a file: nobody reads the output of an app.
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
