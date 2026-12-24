// Real-run check of the Mac app's UI against a real server, without taking the
// user's screen: the shared AcornUI view runs in an off-screen window of a
// process that never activates, and its pixels are read from the view itself
// (no Screen Recording, no pointer, no focus change).
//
//   ACORN_URL=http://server:7777 ACORN_TOKEN=... swift run MacLiveCheck signin codex-acp out.png
//
// "computer <seconds>": serves bots' computer requests for that long with the Mac
// app's real executor (shell, files, background-mode UI actions on an off-screen
// demo window of this process), and prints what bots did (V6).
// "signin <agent>": opens the agent sign-in sheet (V2 from the Mac), waits for the
// server's sign-in URL / device code, saves a PNG, then cancels the sign-in.
import AppKit
import SwiftUI
import AcornComputer
import AcornKit
import AcornUI

@MainActor enum Run {
    static var window: NSWindow?
    static func fail(_ s: String) -> Never { print("FAIL", s); exit(1) }

    static func snapshot(_ view: NSView, to path: String) throws {
        view.layoutSubtreeIfNeeded()
        guard let rep = view.bitmapImageRepForCachingDisplay(in: view.bounds) else { fail("no bitmap") }
        view.cacheDisplay(in: view.bounds, to: rep)
        guard let png = rep.representation(using: .png, properties: [:]) else { fail("no png") }
        try png.write(to: URL(fileURLWithPath: path))
        print("saved", path, Int(rep.size.width), "x", Int(rep.size.height))
    }

    static func signIn(agentId: String, out: String) async {
        let env = ProcessInfo.processInfo.environment
        guard let url = env["ACORN_URL"].flatMap(URL.init(string:)), let token = env["ACORN_TOKEN"] else { fail("set ACORN_URL and ACORN_TOKEN") }
        let store = AcornStore(account: ServerAccount(serverURL: url, token: token, deviceId: "mac-live-check", serverName: "live"))
        await store.refreshAgents()
        guard let agent = store.agents.first(where: { $0.id == agentId }) else { fail("agent \(agentId) not found (\(store.agents.count) agents)") }
        print("agent", agent.name, "installed", agent.installed)
        let before = Set(store.loginFlows.keys)

        let root = AgentSignInSheet(agent: agent).environment(store)
        let host = NSHostingView(rootView: root)
        host.frame = NSRect(x: 0, y: 0, width: 560, height: 640)
        let w = NSWindow(contentRect: NSRect(x: -30000, y: -30000, width: 560, height: 640), styleMask: [.titled], backing: .buffered, defer: false)
        w.contentView = host
        w.orderBack(nil)
        window = w
        let front = NSWorkspace.shared.frontmostApplication?.localizedName ?? "?"
        let pointer = NSEvent.mouseLocation

        // The sheet starts the sign-in by itself (one method) and polls the flow.
        var flow: LoginFlow?
        for _ in 0..<90 {
            try? await Task.sleep(for: .seconds(1))
            flow = store.loginFlows.first(where: { !before.contains($0.key) })?.value
            if let f = flow, f.userCode != nil || f.url != nil || f.state.isFinished { break }
        }
        guard let f = flow else { fail("the sheet started no sign-in") }
        try? await Task.sleep(for: .seconds(1.5)) // let the view show the code
        print("flow", f.id, "state", f.state, "url", f.url ?? "-", "code", f.userCode ?? "-")
        do { try snapshot(host, to: out) } catch { fail("snapshot: \(error)") }
        try? await store.api.cancelLogin(f.id)
        try? await Task.sleep(for: .seconds(1))
        let after = try? await store.api.loginFlow(f.id)
        print("after cancel:", after.map { "\($0.state)" } ?? "?")
        print(NSEvent.mouseLocation == pointer ? "PASS pointer did not move" : "NOTE the pointer moved; normal while someone uses the Mac (Acorn sends input only to the target app)")
        print((NSWorkspace.shared.frontmostApplication?.localizedName ?? "?") == front && !NSApp.isActive ? "PASS front app stayed \(front)" : "FAIL focus changed")
        print(f.userCode != nil && f.url != nil ? "PASS sign-in URL and device code shown" : "FAIL no code")
        exit(f.userCode != nil ? 0 : 1)
    }
}

/// Same bridge as the Mac app's ComputerExecutorAdapter (Apps/macOS/ComputerIntegration.swift).
struct Adapter: AcornKit.ComputerExecutor {
    let executor: AcornComputer.ComputerExecutor
    func perform(_ request: AcornKit.ComputerRequest) async throws -> AcornKit.JSONValue {
        let params = try JSONDecoder().decode([String: AcornComputer.JSONValue].self, from: JSONEncoder().encode(request.params))
        do {
            let result = try await executor.perform(action: request.action, params: params, botId: request.botId, botName: request.botName)
            return try JSONDecoder().decode(AcornKit.JSONValue.self, from: JSONEncoder().encode(result))
        } catch let e as ComputerError {
            throw AcornError(code: e.code.rawValue, message: e.responseText)
        }
    }
}

final class DemoTarget: NSObject {
    var sent: [String] = []
    weak var field: NSTextField?
    @objc func send() { sent.append(field?.stringValue ?? "") }
}

extension Run {
    static let demo = DemoTarget()

    static func computer(seconds: Int) async {
        let env = ProcessInfo.processInfo.environment
        guard let url = env["ACORN_URL"].flatMap(URL.init(string:)), let token = env["ACORN_TOKEN"] else { fail("set ACORN_URL and ACORN_TOKEN") }
        // An off-screen window bots can work in with background mode.
        let w = NSWindow(contentRect: NSRect(x: -30000, y: -30000, width: 420, height: 140), styleMask: [.titled], backing: .buffered, defer: false)
        w.title = "Acorn Demo Note"
        let field = NSTextField(frame: NSRect(x: 20, y: 70, width: 380, height: 24))
        field.placeholderString = "Note text"
        let send = NSButton(title: "Save Note", target: demo, action: #selector(DemoTarget.send))
        send.frame = NSRect(x: 20, y: 20, width: 140, height: 30)
        demo.field = field
        [field, send].forEach { w.contentView!.addSubview($0) }
        w.orderBack(nil)
        window = w

        let safety = ComputerSafety(isEnabled: true)
        safety.showsIndicator = false
        let executor = AcornComputer.ComputerExecutor(safety: safety)
        let store = AcornStore(account: ServerAccount(serverURL: url, token: token, deviceId: "mac-live-check", serverName: "live"))
        store.computerExecutor = Adapter(executor: executor)
        store.start()
        let c = executor.capabilities(displayName: "Sam's MacBook (live check)")
        await store.setComputerCapabilities(AcornKit.ComputerCapabilities(enabled: true, screen: c.screen, accessibility: c.accessibility,
                                                                          shell: c.shell, appleScript: c.appleScript, displayName: c.displayName))
        try? await Task.sleep(for: .seconds(2))
        print("stream", store.streamState, "error", store.lastError?.message ?? "none")
        print("serving computer requests for \(seconds)s as pid \(getpid()); screen=\(c.screen) accessibility=\(c.accessibility)")
        let front = NSWorkspace.shared.frontmostApplication?.localizedName ?? "?"
        let pointer = NSEvent.mouseLocation
        var shown = 0
        for _ in 0..<seconds {
            try? await Task.sleep(for: .seconds(1))
            while shown < safety.log.count {
                let e = safety.log[shown]
                if case .running = e.outcome { break }
                print("ACTION", e.botName, "|", e.action, "|", e.summary, "|", e.outcome)
                shown += 1
            }
        }
        await store.setComputerCapabilities(AcornKit.ComputerCapabilities(enabled: false, screen: false, accessibility: false, shell: false, appleScript: false, displayName: c.displayName))
        print("demo window: field=\"\(field.stringValue)\" saved=\(demo.sent)")
        print(NSEvent.mouseLocation == pointer ? "PASS pointer did not move" : "NOTE the pointer moved; normal while someone uses the Mac (Acorn sends input only to the target app)")
        print((NSWorkspace.shared.frontmostApplication?.localizedName ?? "?") == front && !NSApp.isActive ? "PASS front app stayed \(front)" : "FAIL focus changed")
        exit(0)
    }
}

setvbuf(stdout, nil, _IOLBF, 0)
let app = NSApplication.shared
app.setActivationPolicy(.prohibited)
let args = CommandLine.arguments
if args.count >= 3, args[1] == "computer", let s = Int(args[2]) {
    Task { @MainActor in await Run.computer(seconds: s) }
} else if args.count >= 4, args[1] == "signin" {
    Task { @MainActor in await Run.signIn(agentId: args[2], out: args[3]) }
} else {
    print("usage: MacLiveCheck signin <agent-id> <out.png> | computer <seconds>")
    exit(2)
}
app.run()
