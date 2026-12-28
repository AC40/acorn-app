#if os(macOS)
@_exported import AcornWire
import AppKit
import CoreGraphics
import Foundation
import os

public final class ComputerExecutor: Sendable {
    private let allowsOwnProcess: Bool
    private let shellOutputLimit: Int
    private let readFileLimit: Int
    private let safety: ComputerSafety
    private let mayInput: @Sendable () -> Bool
    private let isOwnWindow: @MainActor @Sendable (CGPoint) -> Bool
    private let hasOwnKeyboard: @MainActor @Sendable () -> Bool
    private let running = RunningTasks()

    @MainActor
    public convenience init(safety: ComputerSafety, allowsOwnProcess: Bool = false) {
        self.init(safety: safety, allowsOwnProcess: allowsOwnProcess, shellOutputLimit: 256 * 1024, readFileLimit: 10 * 1024 * 1024)
    }

    @MainActor
    init(safety: ComputerSafety, allowsOwnProcess: Bool, shellOutputLimit: Int, readFileLimit: Int,
         mayInput: @escaping @Sendable () -> Bool = { ComputerPermissions.accessibility },
         isOwnWindow: @escaping @MainActor @Sendable (CGPoint) -> Bool = { AppActions.isOwnWindow(at: $0) },
         hasOwnKeyboard: @escaping @MainActor @Sendable () -> Bool = { AppActions.hasOwnKeyboard }) {
        self.safety = safety
        self.mayInput = mayInput
        self.isOwnWindow = isOwnWindow
        self.hasOwnKeyboard = hasOwnKeyboard
        self.allowsOwnProcess = allowsOwnProcess
        self.shellOutputLimit = shellOutputLimit
        self.readFileLimit = readFileLimit
        safety.cancelRunning = { [running] in running.cancelAll() }
    }

    @MainActor
    public func capabilities(displayName: String = Host.current().localizedName ?? "Mac") -> ComputerCapabilities {
        ComputerCapabilities(enabled: safety.isEnabled,
                             screen: ComputerPermissions.screenRecording,
                             accessibility: mayInput(),
                             shell: safety.allowedActions.contains(.shell),
                             appleScript: safety.allowedActions.contains(.applescript),
                             displayName: displayName)
    }

    public func perform(action: String, params: [String: JSONValue],
                        botId: String = "", botName: String = "A bot") async throws -> JSONValue {
        guard let action = ComputerAction(rawValue: action) else {
            throw ComputerError(.unknownAction, "Unknown action \"\(action)\".",
                                hint: "Use one of: \(ComputerAction.allCases.map(\.rawValue).joined(separator: ", ")).")
        }
        let command = try ComputerCommand(action, params)
        let task = Task { try await self.run(command, action, botId: botId, botName: botName) }
        let id = running.add(task)
        defer { running.remove(id) }
        return try await withTaskCancellationHandler { try await task.value } onCancel: { task.cancel() }
    }

    private func run(_ command: ComputerCommand, _ action: ComputerAction, botId: String, botName: String) async throws -> JSONValue {
        let entry = try await safety.begin(command, action, botId: botId, botName: botName)
        do {
            let result = try await carryOut(command)
            await safety.end(entry, outcome: .succeeded)
            return result
        } catch let error as ComputerError {
            await safety.end(entry, outcome: .failed(error.message))
            throw error
        } catch {
            await safety.end(entry, outcome: .failed(error is CancellationError ? "Cancelled" : error.localizedDescription))
            if await safety.isStopped {
                throw ComputerError(.stopped, "The user stopped computer use on this Mac.", hint: "Don't retry; ask the user first.")
            }
            throw error
        }
    }

    private func carryOut(_ command: ComputerCommand) async throws -> JSONValue {
        if command.needsAccessibility && !mayInput() { throw ComputerPermissions.accessibilityError() }
        switch command {
        case .screenshot: return try await screenshot()
        case .click(let at, let button, let count):
            let point = try screenPoint(at)
            try await refuseOwnWindow(at: point)
            try await InputEvents.click(at: point, button: button, count: count)
            return ["ok": true]
        case .move(let to):
            let point = try screenPoint(to)
            try await checkStillAllowed()
            InputEvents.move(to: point)
            return ["ok": true]
        case .drag(let from, let to):
            let a = try screenPoint(from), b = try screenPoint(to)
            try await refuseOwnWindow(at: a)
            try await InputEvents.drag(from: a, to: b)
            return ["ok": true]
        case .scroll(let at, let dx, let dy):
            let point = try screenPoint(at)
            try await checkStillAllowed()
            try await InputEvents.scroll(at: point, dx: dx, dy: dy)
            return ["ok": true]
        case .type(let text, let app?): return try await typeToApp(text, app: app)
        case .type(let text, nil):
            try await refuseOwnKeyboard()
            try await InputEvents.type(text)
            return ["ok": true, "typed": .int(text.count)]
        case .key(let combos, let app): return try await press(combos, app: app)
        case .open(let target, let background):
            let resolved = try AppActions.resolve(target)
            try await checkStillAllowed()
            let opened = try await AppActions.open(resolved, background: background)
            return ["ok": true, "opened": .string(opened), "background": .bool(background)]
        case .uiTree(let app, let window, let maxDepth, let maxNodes):
            return try await uiTree(app: app, window: window, maxDepth: maxDepth, maxNodes: maxNodes)
        case .uiPress(let app, let element, let action): return try await uiPress(app: app, element, action: action)
        case .uiSetValue(let app, let element, let text): return try await uiSetValue(app: app, element, text: text)
        case .windowScreenshot(let app, let window): return try await windowScreenshot(app: app, window)
        case .shell(let line, let timeout): return try await shell(line, timeout: timeout)
        case .applescript(let script, let language, let timeout): return try await appleScript(script, language, timeout: timeout)
        case .readFile(let path): return try readFile(resolvePath(path))
        case .writeFile(let path, let data): return try writeFile(resolvePath(path), data)
        case .listApps:
            return ["apps": .array(await AppActions.runningApps().map { a in
                ["name": .string(a.name), "bundleId": a.bundleId.map(JSONValue.string) ?? .null,
                 "pid": .int(Int(a.pid)), "active": .bool(a.active), "hidden": .bool(a.hidden)]
            })]
        case .frontmost:
            let front = await AppActions.frontmost()
            let title = front.pid.flatMap { AppActions.windowTitle(pid: $0) }
            return ["app": front.name.map(JSONValue.string) ?? .null,
                    "bundleId": front.bundleId.map(JSONValue.string) ?? .null,
                    "pid": front.pid.map { JSONValue.int(Int($0)) } ?? .null,
                    "windowTitle": title.map(JSONValue.string) ?? .null]
        }
    }

    func target(_ app: String) async throws -> TargetApp {
        try await MainActor.run { try TargetApp.resolve(app, allowsOwnProcess: allowsOwnProcess) }
    }

    func checkStillAllowed() async throws {
        try Task.checkCancellation()
        guard await MainActor.run(body: { safety.isEnabled && !safety.isStopped }) else { throw CancellationError() }
    }

    private func refuseOwnWindow(at point: CGPoint) async throws {
        try await checkStillAllowed()
        guard !allowsOwnProcess else { return }
        if await isOwnWindow(point) { throw TargetApp.ownAppError() }
    }

    private func refuseOwnKeyboard() async throws {
        try await checkStillAllowed()
        guard !allowsOwnProcess else { return }
        if await hasOwnKeyboard() { throw TargetApp.ownAppError() }
    }

    func screenPoint(_ p: ComputerCommand.ImagePoint, geometry: ScreenGeometry = ScreenCapture.mainDisplayGeometry()) throws -> CGPoint {
        guard geometry.contains(imageX: p.x, imageY: p.y) else {
            let s = geometry.imageSize
            throw ComputerError.invalid("\(p) is outside the screen. Coordinates are pixels in the screenshot (0–\(s.width - 1) × 0–\(s.height - 1)).")
        }
        return geometry.screenPoint(imageX: p.x, imageY: p.y)
    }

    private func pressChecked(_ key: KeyPress, target: TargetApp?) async throws {
        if target == nil { try await refuseOwnKeyboard() } else { try await checkStillAllowed() }
        InputEvents.press(key, toPid: target?.pid)
    }

    private func press(_ combos: [KeyCombo], app: String?) async throws -> JSONValue {
        let target = if let app { try await self.target(app) } else { TargetApp?.none }
        let keys = try await MainActor.run { try combos.map(KeyPress.init) }
        for (i, key) in keys.enumerated() {
            if i > 0 { try await Task.sleep(for: .milliseconds(60)) }
            try await pressChecked(key, target: target)
        }
        var result: [String: JSONValue] = ["ok": true, "pressed": .string(combos.map(\.description).joined(separator: " "))]
        if let target { result["app"] = .string(target.name) }
        return .object(result)
    }

    private func screenshot() async throws -> JSONValue {
        let geometry = ScreenCapture.mainDisplayGeometry()
        let exclude = await MainActor.run { OverlayWindows.ids }
        let image = try await ScreenCapture.captureMainDisplay(geometry: geometry, excludingWindowIDs: exclude)
        let png = try ScreenCapture.pngData(image)
        return ["imageBase64": .string(png.base64EncodedString()),
                "width": .int(image.width), "height": .int(image.height),
                "scale": .number((geometry.imagePixelsPerPoint * 1000).rounded() / 1000),
                "displayWidth": .number(geometry.displayBounds.width), "displayHeight": .number(geometry.displayBounds.height)]
    }

    private func shell(_ command: String, timeout: TimeInterval) async throws -> JSONValue {
        let extra = ["PAGER": "cat", "GIT_PAGER": "cat", "TERM": "dumb", "NO_COLOR": "1", "ACORN_COMPUTER": "1"]
        let r = try await ProcessRunner.run(executable: "/bin/zsh", arguments: ["-lc", command], workingDirectory: NSHomeDirectory(),
                                            environment: ProcessInfo.processInfo.environment.merging(extra) { $1 },
                                            timeout: timeout, outputLimit: shellOutputLimit)
        if r.end == .cancelled { throw CancellationError() }
        func text(_ o: ProcessRunner.Output) -> String {
            String(decoding: o.data, as: UTF8.self) + (o.truncated ? "\n[output truncated at \(shellOutputLimit / 1024) KB]" : "")
        }
        var stderr = text(r.stderr)
        if r.end == .timedOut { stderr += (stderr.isEmpty ? "" : "\n") + "[stopped after \(Int(timeout)) s timeout]" }
        return ["exitCode": .int(Int(r.exitCode)), "stdout": .string(text(r.stdout)), "stderr": .string(stderr),
                "timedOut": .bool(r.end == .timedOut)]
    }

    /// Runs AppleScript in an `osascript` child process: off the main thread, with a timeout,
    /// and killable by Stop. (NSAppleScript is main-thread only and can't be interrupted.)
    private func appleScript(_ script: String, _ language: ComputerCommand.ScriptLanguage, timeout: TimeInterval) async throws -> JSONValue {
        let r = try await ProcessRunner.run(executable: "/usr/bin/osascript", arguments: ["-l", language.rawValue, "-"],
                                            stdin: Data(script.utf8), workingDirectory: NSHomeDirectory(),
                                            timeout: timeout, outputLimit: shellOutputLimit)
        switch r.end {
        case .cancelled: throw CancellationError()
        case .timedOut:
            throw ComputerError(.timeout, "The AppleScript did not finish within \(Int(timeout)) s.",
                                hint: "A dialog may be waiting for the user, or the target app is busy.")
        case .byItself: break
        }
        let output = String(decoding: r.stdout.data, as: UTF8.self).trimmingCharacters(in: .newlines)
        let err = String(decoding: r.stderr.data, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
        guard r.exitCode == 0 else {
            if err.contains("-1743") || err.localizedCaseInsensitiveContains("not authorized to send apple events") {
                throw ComputerError(.automationDenied, "macOS blocked the AppleScript: Acorn may not control that app. (\(err))",
                                    hint: "Ask the user to allow Acorn in System Settings > Privacy & Security > Automation.")
            }
            throw ComputerError(.failed, "The AppleScript failed: \(err.isEmpty ? "exit \(r.exitCode)" : err)")
        }
        return ["output": .string(output)]
    }

    func resolvePath(_ raw: String) -> String {
        let expanded = (raw as NSString).expandingTildeInPath
        return ((expanded.hasPrefix("/") ? expanded : NSHomeDirectory() + "/" + expanded) as NSString).standardizingPath
    }

    private func readFile(_ path: String) throws -> JSONValue {
        let file = (path as NSString).resolvingSymlinksInPath
        guard FileManager.default.fileExists(atPath: file) else { throw ComputerError(.notFound, "No file at \(path).") }
        func size(_ n: Int) -> String { ByteCountFormatter.string(fromByteCount: Int64(n), countStyle: .file) }
        do {
            let attributes = try FileManager.default.attributesOfItem(atPath: file) as NSDictionary
            switch attributes.fileType() {
            case FileAttributeType.typeRegular.rawValue: break
            case FileAttributeType.typeDirectory.rawValue: throw ComputerError.invalid("\(path) is a folder. Use shell with ls to list it.")
            default: throw ComputerError.invalid("\(path) is not a file.")
            }
            let bytes = Int(attributes.fileSize())
            guard bytes <= readFileLimit else {
                throw ComputerError(.tooLarge, "\(path) is \(size(bytes)); the limit is \(size(readFileLimit)).",
                                    hint: "Read part of it with shell (head, tail, sed -n).")
            }
            let data = try Data(contentsOf: URL(fileURLWithPath: file))
            return ["path": .string(path), "size": .int(data.count), "contentBase64": .string(data.base64EncodedString())]
        } catch let error as ComputerError {
            throw error
        } catch {
            throw ComputerError(.failed, "Could not read \(path): \(error.localizedDescription)",
                                hint: "If this is a protected folder (Desktop, Documents, Downloads), macOS may ask the user first.")
        }
    }

    private func writeFile(_ path: String, _ data: Data) throws -> JSONValue {
        let url = URL(fileURLWithPath: path)
        var isDir: ObjCBool = false
        if FileManager.default.fileExists(atPath: path, isDirectory: &isDir), isDir.boolValue {
            throw ComputerError.invalid("\(path) is a folder.")
        }
        do {
            try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
            try data.write(to: url, options: .atomic)
        } catch {
            throw ComputerError(.failed, "Could not write \(path): \(error.localizedDescription)")
        }
        return ["path": .string(path), "size": .int(data.count)]
    }
}

private final class RunningTasks: Sendable {
    private let tasks = OSAllocatedUnfairLock(initialState: [UUID: Task<JSONValue, any Error>]())

    func add(_ task: Task<JSONValue, any Error>) -> UUID {
        let id = UUID()
        tasks.withLock { $0[id] = task }
        return id
    }
    func remove(_ id: UUID) { tasks.withLock { $0[id] = nil } }
    func cancelAll() { for t in tasks.withLock({ Array($0.values) }) { t.cancel() } }
}
#endif
