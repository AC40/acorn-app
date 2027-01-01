import AcornKit
@_spi(Tools) import AcornUI
import AppKit
import OffscreenWindow
import SwiftUI

setvbuf(stdout, nil, _IOLBF, 0)
let nsapp = ShotApp.shared as! ShotApp
nonisolated(unsafe) var lastFront = NSWorkspace.shared.frontmostApplication
NSWorkspace.shared.notificationCenter.addObserver(forName: NSWorkspace.didActivateApplicationNotification, object: nil, queue: .main) { n in
    guard let a = n.userInfo?[NSWorkspace.applicationUserInfoKey] as? NSRunningApplication, a.processIdentifier != getpid() else { return }
    lastFront = a
}
NotificationCenter.default.addObserver(forName: NSApplication.didBecomeActiveNotification, object: nil, queue: .main) { _ in
    ShotApp.tookFocus = true
    let back = lastFront.flatMap { $0.isTerminated ? nil : $0 }
    print("NOTE this process became active; focus goes back to", back?.localizedName ?? "the system")
    MainActor.assumeIsolated {
        if back?.activate() != true { NSApplication.shared.deactivate() }
    }
}
nsapp.setActivationPolicy(.accessory)
MainActor.assumeIsolated { OffscreenWindow.keepsEveryWindowWhereItIsPut() }
func stop(_ why: String) -> Never {
    print(why)
    exit(2)
}
let args = CommandLine.arguments
if args.dropFirst().first == "--help" {
    print("Commands: one JSON object on each line, {\"<command>\":<value>}\n" + MainActor.assumeIsolated { Command.list })
    exit(0)
}
let settings = Array(args.dropFirst(3))
guard args.count >= 3, settings.count.isMultiple(of: 2), stride(from: 0, to: settings.count, by: 2).allSatisfy({ settings[$0].hasPrefix("-") }) else {
    stop("usage: MacShots script.jsonl outdir [-Key value …], or MacShots --help")
}
let env = ProcessInfo.processInfo.environment
guard let url = env["ACORN_URL"].flatMap(URL.init(string:)), let token = env["ACORN_TOKEN"] else { stop("set ACORN_URL and ACORN_TOKEN") }
Task { @MainActor in
    let script: Script
    do {
        script = try Script(String(contentsOfFile: args[1], encoding: .utf8))
        Shots.out = URL(fileURLWithPath: args[2])
        try FileManager.default.createDirectory(at: Shots.out, withIntermediateDirectories: true)
    } catch { stop("FAIL \(error)") }
    let front = NSWorkspace.shared.frontmostApplication?.localizedName ?? "?"
    let pointer = NSEvent.mouseLocation
    Shots.folder = URL(fileURLWithPath: args[1]).deletingLastPathComponent()
    ComposerPasteboard.current = NSPasteboard(name: NSPasteboard.Name("acorn-shots"))
    let store = AcornStore(account: ServerAccount(serverURL: url, token: token, deviceId: "ui-check", serverName: "live"), transport: Shots.net)
    if let kept = env["ACORN_UNSENT"], !kept.isEmpty { store.outboxDirectory = URL(fileURLWithPath: kept).appendingPathComponent("Outbox") }
    let app: AppModel
    do { app = try Command.appWithMadeUpSpeech(store) } catch { stop("FAIL \(error)") }
    QuickMessageCenter.isAllowed = false
    Shots.app = app
    Shots.store = store
    app.openChatWindow = { id in
        // macOS may make this process active when a chat's window opens. It never
        // activates a process of this kind, and still draws its windows.
        nsapp.setActivationPolicy(.prohibited)
        Shots.chat?.close()
        let w = Shots.makeWindow(ChatWindowContent(chatId: id).environment(app).frame(minWidth: 480, minHeight: 400), size: CGSize(width: 720, height: 760))
        w.titlebarAppearsTransparent = true
        w.titleVisibility = .hidden
        w.identifier = .init("chat")
        Shots.chat = w
    }
    app.showMainWindow = { print("main window comes forward") }
    AppPresence.shared.force(true)
    store.start()
    await store.refreshAll()
    CallDesk.toolsPresent = { panel in
        panel.animationBehavior = .none
        panel.setFrameOrigin(OffscreenWindow.origin)
        panel.orderBack(nil)
    }
    let root = AcornRootView().environment(app)
        .environment(\.voiceModeView) { context in AnyView(Text("Voice mode").onAppear { context.attach(SilentVoice()) }) }
        .mainWindowMinimum()
    Shots.main = Shots.makeWindow(root, size: CGSize(width: 1240, height: 820), toolbar: true)
    Shots.main.identifier = .init("main")
    try await Task.sleep(for: .seconds(1.5))
    await script.run()
    try? FileManager.default.removeItem(at: Command.speechFile)
    print(NSEvent.mouseLocation == pointer ? "PASS pointer untouched" : "NOTE pointer moved (the user is using the Mac; we sent no pointer input)")
    if nsapp.isReallyActive || ShotApp.tookFocus { Shots.failed("this process took the focus") }
    else if (NSWorkspace.shared.frontmostApplication?.localizedName ?? "?") == front { print("PASS front app stayed \(front)") }
    else { print("NOTE the user went to another app; we never were active") }
    exit(Shots.failures == 0 ? 0 : 1)
}
nsapp.run()
