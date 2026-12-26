// Pictures of the real Mac UI (window, toolbar, sidebar, pages) against a
// live server, without the user's screen: the windows sit far off screen in a
// process that never activates, input goes to the window directly (the
// pointer never moves) and pictures come from the window server for our own
// windows only (no Screen Recording permission needed).
//
//   ACORN_URL=http://server:7777 ACORN_TOKEN=… swift run MacShots script.jsonl outdir
//   swift run MacShots --help      every command of a script
//
// After the folder come settings for this run alone, as every Mac app takes
// them: -AppleLanguages '(de)' shows the app in German.
//
// A script has one JSON object on each line; # starts a comment. A line may
// hold several commands; they run in the order they are written. The script
// is checked before anything runs. Exit code: 0, 1 when something did not go
// as the script says (a FAIL line tells what), 2 when the script is wrong.
import AcornKit
@_spi(Tools) import AcornUI
import AppKit
import OffscreenWindow
import SwiftUI

setvbuf(stdout, nil, _IOLBF, 0)
let nsapp = ShotApp.shared as! ShotApp
// The system may pick this process when the user's front app goes away. Then
// the focus goes straight back to the app the user was in.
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
func stop(_ why: String) -> Never {
    print(why)
    exit(2)
}
let args = CommandLine.arguments
if args.dropFirst().first == "--help" {
    print("Commands: one JSON object on each line, {\"<command>\":<value>}\n" + MainActor.assumeIsolated { Command.list })
    exit(0)
}
// Foundation reads the pairs behind the folder by itself; here they only have to be pairs.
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
        // Before anything can ask for a microphone or a speaker.
        try Command.writeSpeech()
        Shots.out = URL(fileURLWithPath: args[2])
        try FileManager.default.createDirectory(at: Shots.out, withIntermediateDirectories: true)
    } catch { stop("FAIL \(error)") }
    let front = NSWorkspace.shared.frontmostApplication?.localizedName ?? "?"
    let pointer = NSEvent.mouseLocation
    Shots.folder = URL(fileURLWithPath: args[1]).deletingLastPathComponent()
    ComposerPasteboard.current = NSPasteboard(name: NSPasteboard.Name("acorn-shots"))
    let store = AcornStore(account: ServerAccount(serverURL: url, token: token, deviceId: "ui-check", serverName: "live"), transport: Shots.net)
    // Unsent messages stay between two runs, as they do in the app.
    if let kept = env["ACORN_UNSENT"], !kept.isEmpty { store.outboxDirectory = URL(fileURLWithPath: kept).appendingPathComponent("Outbox") }
    let app = AppModel(store: store)
    QuickMessageCenter.isAllowed = false
    Shots.app = app
    Shots.store = store
    // There are no window scenes here: a chat's own window is made by hand.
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
    // This process is never the front app; what it shows counts as seen all the same.
    AppPresence.shared.force(true)
    store.start()
    await store.refreshAll()
    let root = AcornRootView().environment(app)
        .environment(\.voiceModeView) { _ in AnyView(Text("Voice mode")) } // the call itself is in the app; its button shows here
        .frame(minWidth: 640, minHeight: 480)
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
