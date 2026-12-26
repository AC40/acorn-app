#if os(macOS) // AcornComputer is macOS-only; on iOS it is an empty shell.
import AppKit
import Foundation
import Testing
@testable import AcornComputer

/// These tests never move the mouse, press keys, open apps or show windows.
/// Input actions are only tested without the permission for them.
@Suite("Computer executor on this Mac", .serialized)
@MainActor
struct ExecutorTests {
    let safety: ComputerSafety
    let executor: ComputerExecutor
    let temp: URL

    init() throws {
        safety = ComputerSafety(isEnabled: true)
        safety.showsIndicator = false // never put a window on the user's screen in tests
        executor = ComputerExecutor(safety: safety)
        temp = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-computer-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: temp, withIntermediateDirectories: true)
    }

    private func expectError(_ code: ComputerError.Code, _ body: () async throws -> JSONValue) async -> ComputerError? {
        do {
            let r = try await body()
            Issue.record("expected \(code), got \(r)")
            return nil
        } catch let e as ComputerError {
            #expect(e.code == code, "\(e)")
            return e
        } catch {
            Issue.record("expected \(code), got \(error)")
            return nil
        }
    }

    @Test func refusesEverythingWhenDisabled() async {
        safety.isEnabled = false
        let e = await expectError(.disabled) { try await executor.perform(action: "list_apps", params: [:]) }
        #expect(e?.hint?.contains("Let bots use this Mac") == true)
        safety.isEnabled = true
        #expect(executor.capabilities(displayName: "Test").enabled)
    }

    @Test func unknownActionListsTheValidOnes() async {
        let e = await expectError(.unknownAction) { try await executor.perform(action: "teleport", params: [:]) }
        #expect(e?.hint?.contains("screenshot") == true)
    }

    @Test func shellReturnsOutputAndExitCode() async throws {
        let r = try await executor.perform(action: "shell", params: ["command": "echo hello; echo oops >&2; echo $ACORN_COMPUTER; exit 3"])
        #expect(r["exitCode"] == 3)
        #expect(r["stdout"]?.stringValue == "hello\n1\n")
        #expect(r["stderr"]?.stringValue == "oops\n")
        #expect(r["timedOut"] == false)
        let path = try await executor.perform(action: "shell", params: ["command": "echo $PATH; pwd"])
        #expect(path["stdout"]?.stringValue?.contains("/usr/bin") == true)
        #expect(path["stdout"]?.stringValue?.contains(NSHomeDirectory()) == true)
    }

    @Test func shellTimesOutAndKillsTheWholeGroup() async throws {
        let marker = temp.appendingPathComponent("child-alive").path
        let start = Date()
        let r = try await executor.perform(action: "shell", params: [
            "command": .string("(sleep 3; touch '\(marker)') & sleep 30"),
            "timeoutSeconds": 1,
        ])
        let elapsed = Date().timeIntervalSince(start)
        #expect(r["timedOut"] == true)
        #expect(elapsed < 5, "took \(elapsed)")
        #expect(r["stderr"]?.stringValue?.contains("timeout") == true)
        try await Task.sleep(for: .seconds(3.5))
        #expect(!FileManager.default.fileExists(atPath: marker), "the background child survived the timeout")
    }

    @Test func shellOutputIsCapped() async throws {
        let small = ComputerExecutor(safety: safety, allowsOwnProcess: false, shellOutputLimit: 1000, readFileLimit: 1000)
        let r = try await small.perform(action: "shell", params: ["command": "head -c 200000 /dev/zero | tr '\\0' a"])
        let out = r["stdout"]?.stringValue ?? ""
        #expect(out.hasPrefix(String(repeating: "a", count: 1000)))
        #expect(out.contains("[output truncated"))
        #expect(out.count < 1100)
    }

    @Test func stopKillsRunningWorkAndBlocksNewRequests() async throws {
        let running = Task { try await executor.perform(action: "shell", params: ["command": "sleep 30"], botId: "b1", botName: "Nova") }
        try await Task.sleep(for: .milliseconds(500))
        var stoppedBots: Set<String> = []
        safety.onStop = { stoppedBots = $0 }
        let start = Date()
        safety.stopAll()
        let result = await running.result
        #expect(Date().timeIntervalSince(start) < 3)
        if case .success = result { Issue.record("the shell should have been stopped") }
        #expect(stoppedBots == ["b1"])
        #expect(safety.isStopped)

        let e = await expectError(.stopped) { try await executor.perform(action: "list_apps", params: [:]) }
        #expect(e?.hint?.contains("Don't retry") == true)

        safety.resume()
        let ok = try await executor.perform(action: "shell", params: ["command": "echo back"])
        #expect(ok["stdout"]?.stringValue == "back\n")
        #expect(safety.log.contains { $0.action == "shell" && $0.outcome != .running })
    }

    @Test func cancellingTheCallerEndsTheCommand() async throws {
        let pending = Task { try await executor.perform(action: "shell", params: ["command": "sleep 20"]) }
        try await Task.sleep(for: .milliseconds(400))
        let start = Date()
        pending.cancel()
        await #expect(throws: CancellationError.self) { try await pending.value }
        #expect(Date().timeIntervalSince(start) < 3)
        #expect(safety.log.last?.outcome == .failed("Cancelled"))
    }

    @Test func appleScriptReturnsValues() async throws {
        let r = try await executor.perform(action: "applescript", params: ["script": "set x to 6\nreturn x * 7"])
        #expect(r["output"] == "42")
        let js = try await executor.perform(action: "applescript", params: ["script": "[1,2,3].map(n => n * 2).join(',')", "language": "javascript"])
        #expect(js["output"] == "2,4,6")
        let list = try await executor.perform(action: "applescript", params: ["script": "return {\"a\", \"b\"}"])
        #expect(list["output"] == "a, b")
        let e = await expectError(.failed) { try await executor.perform(action: "applescript", params: ["script": "this is not applescript ("]) }
        #expect(e?.message.contains("AppleScript failed") == true)
        let t = await expectError(.timeout) { try await executor.perform(action: "applescript", params: ["script": "delay 5", "timeoutSeconds": 1]) }
        #expect(t != nil)
    }

    @Test func readsAndWritesFiles() async throws {
        let path = temp.appendingPathComponent("nested/dir/hello.txt").path
        let content = "Grüße from Acorn 🌰\n"
        let w = try await executor.perform(action: "write_file", params: [
            "path": .string(path), "contentBase64": .string(Data(content.utf8).base64EncodedString()),
        ])
        #expect(w["size"] == .int(Data(content.utf8).count))
        let r = try await executor.perform(action: "read_file", params: ["path": .string(path)])
        let back = Data(base64Encoded: r["contentBase64"]?.stringValue ?? "").map { String(decoding: $0, as: UTF8.self) }
        #expect(back == content)

        _ = await expectError(.notFound) { try await executor.perform(action: "read_file", params: ["path": .string(temp.appendingPathComponent("missing").path)]) }
        _ = await expectError(.invalidParams) { try await executor.perform(action: "read_file", params: ["path": .string(temp.path)]) }
        _ = await expectError(.invalidParams) { try await executor.perform(action: "write_file", params: ["path": .string(path), "contentBase64": "%%%"]) }

        let tiny = ComputerExecutor(safety: safety, allowsOwnProcess: false, shellOutputLimit: 1000, readFileLimit: 4)
        let big = await expectError(.tooLarge) { try await tiny.perform(action: "read_file", params: ["path": .string(path)]) }
        #expect(big?.hint?.contains("head") == true)

        #expect(executor.resolvePath("~/x/../y") == NSHomeDirectory() + "/y")
        #expect(executor.resolvePath("notes.txt") == NSHomeDirectory() + "/notes.txt")
    }

    @Test func listsAppsAndTheFrontmostApp() async throws {
        let r = try await executor.perform(action: "list_apps", params: [:])
        let apps = r["apps"]?.arrayValue ?? []
        print("[computer] \(apps.count) apps: \(apps.compactMap { $0["name"]?.stringValue }.prefix(8).joined(separator: ", "))")
        #expect(!apps.isEmpty)
        #expect(apps.allSatisfy { $0["name"]?.stringValue?.isEmpty == false && $0["pid"]?.intValue != nil })
        let front = try await executor.perform(action: "frontmost", params: [:])
        print("[computer] frontmost: \(front)")
        #expect(front["app"]?.stringValue != nil)
        #expect(front.objectValue?.keys.contains("windowTitle") == true)
    }

    @Test func inputActionsNeedAccessibility() async throws {
        let executor = ComputerExecutor(safety: safety, allowsOwnProcess: false, shellOutputLimit: 1000, readFileLimit: 1000, mayInput: { false })
        for (action, params) in [("click", ["x": 10, "y": 10]), ("type", ["text": "hi"]), ("key", ["keys": "cmd+space"]),
                                 ("scroll", ["x": 10, "y": 10, "dy": 100]), ("move", ["x": 1, "y": 1]),
                                 ("drag", ["fromX": 1, "fromY": 1, "toX": 5, "toY": 5])] as [(String, [String: JSONValue])] {
            let e = await expectError(.accessibilityDenied) { try await executor.perform(action: action, params: params) }
            #expect(e?.hint?.contains("Accessibility") == true)
        }
        #expect(executor.capabilities().accessibility == false)
    }

    @Test func screenshotWorksOrExplainsThePermission() async throws {
        if ComputerPermissions.screenRecording {
            let r = try await executor.perform(action: "screenshot", params: [:])
            let g = ScreenCapture.mainDisplayGeometry()
            #expect(r["width"]?.intValue == g.imageSize.width)
            #expect(r["height"]?.intValue == g.imageSize.height)
            #expect(max(g.imageSize.width, g.imageSize.height) <= 1568)
            let png = Data(base64Encoded: r["imageBase64"]?.stringValue ?? "")
            #expect(png?.prefix(4) == Data([0x89, 0x50, 0x4E, 0x47]))
            print("[computer] screenshot \(r["width"]!)x\(r["height"]!) scale \(r["scale"]!)")
        } else {
            let e = await expectError(.screenRecordingDenied) { try await executor.perform(action: "screenshot", params: [:]) }
            print("[computer] screenshot blocked as expected: \(e?.responseText ?? "")")
            #expect(e?.hint?.contains("Screen & System Audio Recording") == true)
            #expect(executor.capabilities().screen == false)
        }
    }

    @Test func clickCoordinatesAreValidated() throws {
        let g = ScreenGeometry(displayBounds: CGRect(x: 0, y: 0, width: 1512, height: 982), backingScale: 2)
        let p = try executor.screenPoint(.init(x: 784, y: 509), geometry: g)
        #expect(abs(p.x - 756.5) < 1 && abs(p.y - 491.4) < 1)
        #expect(throws: ComputerError.self) { try executor.screenPoint(.init(x: 5000, y: 10), geometry: g) }
        #expect(throws: ComputerError.self) { try ComputerCommand(.click, ["x": 10]) }
        #expect(try ComputerCommand(.move, ["x": 10, "y": "20"]) == .move(.init(x: 10, y: 20)))
    }

    @Test func resolvesOpenTargetsWithoutOpeningThem() throws {
        typealias T = AppActions.OpenTarget
        #expect(try AppActions.resolve("https://acorn.app/docs") == T.url(URL(string: "https://acorn.app/docs")!))
        #expect(try AppActions.resolve("mailto:hi@example.com") == T.url(URL(string: "mailto:hi@example.com")!))
        #expect(try AppActions.resolve("example.com/path") == T.url(URL(string: "https://example.com/path")!))
        #expect(try AppActions.resolve("~/") == T.file(URL(fileURLWithPath: NSHomeDirectory())))
        let safari = try AppActions.resolve("safari")
        #expect(safari == T.application(URL(fileURLWithPath: "/Applications/Safari.app")))
        if case .application(let u) = try AppActions.resolve("com.apple.TextEdit") {
            #expect(u.lastPathComponent == "TextEdit.app")
        } else { Issue.record("bundle id not resolved") }
        if case .application(let u) = try AppActions.resolve("Terminal") {
            #expect(u.lastPathComponent == "Terminal.app")
        } else { Issue.record("Terminal not found") }
        #expect(throws: ComputerError.self) { try AppActions.resolve("No Such App 12345") }
        #expect(throws: ComputerError.self) { try AppActions.resolve("/no/such/path") }
    }

    @Test func logSummariesNeverContainTypedText() throws {
        let s = try ComputerCommand(.type, ["text": "my secret password"]).summary
        #expect(s == "Typed 18 characters")
        #expect(try ComputerCommand(.click, ["x": 10, "y": 20, "count": 2]).summary == "Double-clicked at 10, 20")
        #expect(try ComputerCommand(.key, ["keys": "cmd+shift+t"]).summary == "Pressed ⇧⌘T")
        #expect(try ComputerCommand(.scroll, ["x": 1, "y": 2, "dy": -300]).summary == "Scrolled up at 1, 2")
    }

    @Test func capabilitiesFollowTheSwitches() {
        safety.allowedActions.remove(.shell)
        let caps = executor.capabilities(displayName: "Studio")
        #expect(caps.shell == false && caps.appleScript == true && caps.displayName == "Studio")
        #expect(caps.screen == ComputerPermissions.screenRecording)
    }
}
#endif
