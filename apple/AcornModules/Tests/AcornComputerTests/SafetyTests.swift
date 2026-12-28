#if os(macOS)
import ApplicationServices
import Foundation
import Testing
@testable import AcornComputer

@Suite("Stop and its limits", .serialized)
@MainActor
struct SafetyTests {
    let safety: ComputerSafety
    let executor: ComputerExecutor

    init() {
        safety = ComputerSafety(isEnabled: true)
        safety.showsIndicator = false
        safety.stoppedNotice = 0.05
        executor = ComputerExecutor(safety: safety)
    }

    private func until(_ seconds: Double, _ done: () -> Bool) async throws -> Bool {
        for _ in 0..<Int(seconds * 50) { if done() { return true }; try await Task.sleep(for: .milliseconds(20)) }
        return done()
    }

    private func begin(_ bot: String) throws -> UUID { try safety.begin(.screenshot, .screenshot, botId: bot, botName: bot) }

    @Test func stopMeansTheBotsThatActNow() async throws {
        safety.idleTimeout = 0.05
        var stopped: Set<String> = []
        safety.onStop = { stopped = $0 }
        safety.end(try begin("finch"), outcome: .succeeded)
        #expect(try await until(2) { !safety.isActive })
        _ = try begin("nova")
        safety.stopAll()
        #expect(stopped == ["nova"])
    }

    @Test func theIndicatorGoesWhenAnActionOutlivesStop() async throws {
        let slow = try begin("nova")
        safety.stopAll()
        #expect(try await !until(0.3) { !safety.isActive }, "it went while the action still ran")
        safety.end(slow, outcome: .failed("Cancelled"))
        #expect(try await until(2) { !safety.isActive })
    }

    @Test func aBotCannotReachAcornItself() async throws {
        for (action, params) in [("ui_tree", [:]), ("ui_press", ["query": "Allow"]), ("window_screenshot", [:])] as [(String, [String: JSONValue])] {
            do {
                _ = try await executor.perform(action: action, params: params.merging(["app": .int(Int(getpid()))]) { $1 })
                Issue.record("\(action) worked on Acorn")
            } catch let e as ComputerError { #expect(e.code == .actionNotAllowed, "\(action): \(e)") }
        }
    }

    private func refused(_ action: String, _ params: [String: JSONValue], by executor: ComputerExecutor) async {
        let e = await #expect(throws: ComputerError.self, "\(action)") { try await executor.perform(action: action, params: params) }
        #expect(e?.code == .actionNotAllowed, "\(action)")
    }

    @Test func aBotCannotClickInAWindowOfAcorn() async {
        let executor = ComputerExecutor(safety: safety, allowsOwnProcess: false, shellOutputLimit: 1000, readFileLimit: 1000,
                                        mayInput: { true }, isOwnWindow: { _ in true }, hasOwnKeyboard: { false })
        await refused("click", ["x": 0, "y": 0, "button": "middle"], by: executor)
        await refused("drag", ["fromX": 0, "fromY": 0, "toX": 0, "toY": 0], by: executor)
    }

    @Test func aBotCannotPressKeysWhileAcornHasTheKeyboard() async {
        let executor = ComputerExecutor(safety: safety, allowsOwnProcess: false, shellOutputLimit: 1000, readFileLimit: 1000,
                                        mayInput: { true }, isOwnWindow: { _ in false }, hasOwnKeyboard: { true })
        await refused("key", ["keys": "f20"], by: executor)
    }

    @Test func aPasswordIsNeverShownToABot() {
        #expect(AXApp.maskedIfSecure("hunter2-and-more", subrole: kAXSecureTextFieldSubrole) == "••••••••")
        #expect(AXApp.maskedIfSecure("plain", subrole: nil) == "plain")
    }

    @Test func onlyRealFilesAreRead() async throws {
        let e = await #expect(throws: ComputerError.self) { try await executor.perform(action: "read_file", params: ["path": "/dev/null"]) }
        #expect(e?.code == .invalidParams)
    }

    @Test func aPointFarOutsideIsAnErrorNotACrash() throws {
        let g = ScreenGeometry(displayBounds: CGRect(x: 0, y: 0, width: 1512, height: 982), backingScale: 2)
        #expect(throws: ComputerError.self) { try executor.screenPoint(.init(x: 1e30, y: 5), geometry: g) }
    }

    @Test func aProgramThatDoesNotReadItsInputIsNoCrash() async throws {
        let r = try await ProcessRunner.run(executable: "/usr/bin/true", arguments: [], stdin: Data(count: 1 << 20), workingDirectory: "/", timeout: 5, outputLimit: 100)
        #expect(r.exitCode == 0)
    }

    @Test func aBackgroundChildDoesNotHoldTheAnswer() async throws {
        let start = Date()
        let r = try await executor.perform(action: "shell", params: ["command": "sleep 6 & echo started"])
        #expect(r["stdout"] == "started\n" && r["exitCode"] == 0)
        #expect(Date().timeIntervalSince(start) < 4)
    }

    @Test func wordsThatMeanNothingAreRefused() throws {
        for (action, params) in [(.click, ["x": 1, "y": 1, "button": "side"]), (.uiPress, ["app": "Mail", "query": "Send", "action": "explode"]),
                                 (.uiPress, ["app": "Mail"]), (.uiTree, [:]), (.scroll, ["x": 1, "y": 1])] as [(ComputerAction, [String: JSONValue])] {
            let e = #expect(throws: ComputerError.self) { try ComputerCommand(action, params) }
            #expect(e?.code == .invalidParams)
        }
    }

    @Test func theContextMenuHasAllItsNames() {
        for word in ["menu", "showmenu", "ShowMenu", "AXShowMenu"] { #expect(UIAction(word: word) == .menu) }
        #expect(UIAction(name: "AXShowMenu") == .menu && UIAction.menu.name == "AXShowMenu")
    }

    @Test func aWindowThatIsNotThereIsSaid() throws {
        let windows = [AppWindow(title: "Inbox", isOnScreen: true, area: 100), AppWindow(title: "Draft", isOnScreen: false, area: 900),
                       AppWindow(title: "Rules", isOnScreen: true, area: 400)]
        #expect(try AppWindow.pick(nil, from: windows, of: "Mail") == 2)
        #expect(try AppWindow.pick(.title("draf"), from: windows, of: "Mail") == 1)
        #expect(try AppWindow.pick(.index(0), from: windows, of: "Mail") == 0)
        for wrong in [ComputerCommand.WindowRef.title("Budget"), .index(3), .index(-1)] {
            let e = #expect(throws: ComputerError.self) { try AppWindow.pick(wrong, from: windows, of: "Mail") }
            #expect(e?.code == .notFound && e?.hint?.contains("Draft") == true)
        }
    }
}
#endif
