#if os(macOS)
import AppKit
import CoreGraphics
import Foundation

/// Carries out computer actions from bots on this Mac (PROTOCOL.md "Computer actions").
///
/// Wire it to the WebSocket: decode `computer.request` into `ComputerRequest`, call
/// `handle(_:)`, send the returned `ComputerResponse.message`. Forward `computer.cancel`
/// to `cancel(requestId:)`. Every action goes through `ComputerSafety` (kill switch,
/// log, Stop, indicator).
public final class ComputerExecutor: Sendable {
    public struct Configuration: Sendable {
        public var shellDefaultTimeout: TimeInterval = 60
        public var shellMaxTimeout: TimeInterval = 600
        /// Max bytes kept of stdout and of stderr each.
        public var shellOutputLimit = 256 * 1024
        public var appleScriptTimeout: TimeInterval = 60
        public var readFileLimit = 10 * 1024 * 1024
        public var writeFileLimit = 25 * 1024 * 1024
        public var typeTextLimit = 20_000
        /// Shell used for `shell` (`-lc` so the user's PATH from their login profile applies).
        public var shellPath = "/bin/zsh"
        /// Working directory for shell commands and relative file paths.
        public var homeDirectory = NSHomeDirectory()

        public init() {}
    }

    public let configuration: Configuration
    public let safety: ComputerSafety
    private let tasks = RunningTasks()

    @MainActor
    public init(configuration: Configuration = .init(), safety: ComputerSafety) {
        self.configuration = configuration
        self.safety = safety
        let tasks = tasks
        safety.cancelRunning = { tasks.cancelAll() }
    }

    /// What this Mac can do right now (send as `computer.status` / `PATCH /api/devices/me`).
    @MainActor
    public func capabilities(displayName: String = Host.current().localizedName ?? "Mac") -> ComputerCapabilities {
        ComputerCapabilities(enabled: safety.isEnabled,
                             screen: ComputerPermissions.screenRecording,
                             accessibility: ComputerPermissions.accessibility,
                             shell: safety.allowedActions.contains(.shell),
                             appleScript: safety.allowedActions.contains(.applescript),
                             displayName: displayName)
    }

    /// Runs a request and always returns a response (errors become `ok: false` with a human message).
    public func handle(_ request: ComputerRequest) async -> ComputerResponse {
        let task = Task {
            try await self.perform(action: request.action, params: request.params,
                                   botId: request.botId, botName: request.botName)
        }
        tasks.add(request.requestId, cancel: { task.cancel() })
        defer { tasks.remove(request.requestId) }
        do {
            let result = try await task.value
            return ComputerResponse(requestId: request.requestId, ok: true, result: result, error: nil)
        } catch let e as ComputerError {
            return ComputerResponse(requestId: request.requestId, ok: false, result: nil, error: e.responseText)
        } catch is CancellationError {
            let stopped = await MainActor.run { safety.isStopped }
            let text = stopped ? "The user stopped computer use on this Mac. Don't retry; ask the user first." : "The request was cancelled."
            return ComputerResponse(requestId: request.requestId, ok: false, result: nil, error: text)
        } catch {
            return ComputerResponse(requestId: request.requestId, ok: false, result: nil, error: error.localizedDescription)
        }
    }

    /// `computer.cancel {requestId}`.
    public func cancel(requestId: String) {
        tasks.cancel(requestId)
    }

    /// Runs one action. Throws `ComputerError` (or `CancellationError` when cancelled).
    /// Stop (`ComputerSafety.stopAll()`) cancels it and kills processes it started.
    public func perform(action: String, params: [String: JSONValue],
                        botId: String = "", botName: String = "A bot") async throws -> JSONValue {
        let id = UUID().uuidString
        let inner = Task { try await self.performNow(action: action, params: params, botId: botId, botName: botName) }
        tasks.add(id, cancel: { inner.cancel() })
        defer { tasks.remove(id) }
        return try await withTaskCancellationHandler {
            try await inner.value
        } onCancel: {
            inner.cancel()
        }
    }

    private func performNow(action: String, params: [String: JSONValue], botId: String, botName: String) async throws -> JSONValue {
        guard let act = ComputerAction(rawValue: action) else {
            throw ComputerError(.unknownAction, "Unknown action \"\(action)\".",
                                hint: "Use one of: \(ComputerAction.allCases.map(\.rawValue).joined(separator: ", ")).")
        }
        let entry = try await MainActor.run { try safety.begin(action: act, params: params, botId: botId, botName: botName) }
        do {
            let result = try await run(act, params)
            await MainActor.run { safety.end(entry, outcome: .succeeded) }
            return result
        } catch {
            let stopped = await MainActor.run { safety.isStopped }
            let message = (error as? ComputerError)?.message ?? (error is CancellationError ? "Cancelled" : error.localizedDescription)
            await MainActor.run { safety.end(entry, outcome: .failed(message)) }
            if stopped && !(error is ComputerError) {
                throw ComputerError(.stopped, "The user stopped computer use on this Mac.", hint: "Don't retry; ask the user first.")
            }
            throw error
        }
    }

    // MARK: Actions

    private func run(_ action: ComputerAction, _ p: [String: JSONValue]) async throws -> JSONValue {
        if action.needsAccessibility && !ComputerPermissions.accessibility {
            throw ComputerPermissions.accessibilityError()
        }
        switch action {
        case .screenshot: return try await screenshot()
        case .click:
            let point = try screenPoint(p, "x", "y")
            let button = InputEvents.Button(rawValue: p["button"]?.stringValue?.lowercased() ?? "left") ?? .left
            let count = min(max(p["count"]?.intValue ?? 1, 1), 3)
            try await checkStillAllowed()
            await InputEvents.click(at: point, button: button, count: count)
            return ["ok": true]
        case .move:
            let point = try screenPoint(p, "x", "y")
            try await checkStillAllowed()
            InputEvents.move(to: point)
            return ["ok": true]
        case .drag:
            let from = try screenPoint(p, "fromX", "fromY")
            let to = try screenPoint(p, "toX", "toY")
            try await checkStillAllowed()
            try await InputEvents.drag(from: from, to: to)
            return ["ok": true]
        case .scroll:
            let point = try screenPoint(p, "x", "y")
            let dx = Int32(clamping: p["dx"]?.intValue ?? 0)
            let dy = Int32(clamping: p["dy"]?.intValue ?? 0)
            guard dx != 0 || dy != 0 else { throw ComputerError.invalid("scroll needs dx or dy (pixels; dy > 0 scrolls down).") }
            try await checkStillAllowed()
            await InputEvents.scroll(at: point, dx: dx, dy: dy)
            return ["ok": true]
        case .type:
            guard let text = p["text"]?.stringValue else { throw ComputerError.invalid("type needs text.") }
            guard text.count <= configuration.typeTextLimit else {
                throw ComputerError(.tooLarge, "That text is too long to type (\(text.count) characters, limit \(configuration.typeTextLimit)).",
                                    hint: "Write long text to a file with write_file, or paste it in parts.")
            }
            if let app = TargetApp.ref(p), !app.isEmpty { return try await typeToApp(text, app: app) }
            try await checkStillAllowed()
            try await InputEvents.type(text, isCancelled: { Task.isCancelled })
            return ["ok": true, "typed": .int(text.count)]
        case .key:
            guard let keys = p["keys"]?.stringValue else { throw ComputerError.invalid("key needs keys, for example \"cmd+shift+t\".") }
            let combos: [KeyCombo]
            do { combos = try KeyCombo.parseSequence(keys) } catch {
                throw ComputerError.invalid(error.localizedDescription)
            }
            if let app = TargetApp.ref(p), !app.isEmpty { return try await keyToApp(combos, app: app) }
            try await checkStillAllowed()
            for (i, combo) in combos.enumerated() {
                try Task.checkCancellation()
                guard combo.resolved(layout: KeyboardLayout.shared.lookup) != nil else {
                    throw ComputerError.invalid("The key \"\(combo)\" can't be pressed on this keyboard. Use type for text.")
                }
                InputEvents.press(combo)
                if i < combos.count - 1 { try await Task.sleep(for: .milliseconds(60)) }
            }
            return ["ok": true, "pressed": .string(combos.map(\.description).joined(separator: " "))]
        case .open:
            guard let target = p["target"]?.stringValue else { throw ComputerError.invalid("open needs a target: an app name, a URL or a path.") }
            let resolved = try AppActions.resolve(target)
            try await checkStillAllowed()
            let background = p["background"]?.boolValue ?? false
            let opened = try await AppActions.open(resolved, background: background)
            return ["ok": true, "opened": .string(opened), "background": .bool(background)]
        case .uiTree: return try await uiTree(p)
        case .uiPress: return try await uiPress(p)
        case .uiSetValue: return try await uiSetValue(p)
        case .windowScreenshot: return try await windowScreenshot(p)
        case .shell: return try await shell(p)
        case .applescript: return try await appleScript(p)
        case .readFile: return try readFile(p)
        case .writeFile: return try writeFile(p)
        case .listApps:
            let apps = await AppActions.runningApps()
            return ["apps": .array(apps.map { a in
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

    /// Re-checks Stop right before real input is posted (the user may have pressed Stop meanwhile).
    private func checkStillAllowed() async throws {
        try Task.checkCancellation()
        let ok = await MainActor.run { safety.isEnabled && !safety.isStopped }
        if !ok { throw CancellationError() }
    }

    /// Converts screenshot pixel coordinates (from params) to a global screen point.
    func screenPoint(_ p: [String: JSONValue], _ xKey: String, _ yKey: String,
                     geometry: ScreenGeometry = ScreenCapture.mainDisplayGeometry()) throws -> CGPoint {
        guard let x = p[xKey]?.doubleValue, let y = p[yKey]?.doubleValue else {
            throw ComputerError.invalid("Missing \(xKey)/\(yKey). Coordinates are pixels in the latest screenshot.")
        }
        guard geometry.contains(imageX: x, imageY: y) else {
            let s = geometry.imageSize
            throw ComputerError.invalid("\(xKey), \(yKey) = \(Int(x)), \(Int(y)) is outside the screen. Coordinates are pixels in the screenshot (0–\(s.width - 1) × 0–\(s.height - 1)).")
        }
        return geometry.screenPoint(imageX: x, imageY: y)
    }

    private func screenshot() async throws -> JSONValue {
        let geometry = ScreenCapture.mainDisplayGeometry()
        let exclude = await MainActor.run { OverlayWindows.ids }
        let image = try await ScreenCapture.captureMainDisplay(geometry: geometry, excludingWindowIDs: exclude)
        let png = try ScreenCapture.pngData(image)
        return ["imageBase64": .string(png.base64EncodedString()),
                "width": .int(image.width), "height": .int(image.height),
                "scale": .number((Double(image.width) / geometry.displayBounds.width * 1000).rounded() / 1000),
                "displayWidth": .number(geometry.displayBounds.width), "displayHeight": .number(geometry.displayBounds.height)]
    }

    private func shell(_ p: [String: JSONValue]) async throws -> JSONValue {
        guard let command = p["command"]?.stringValue, !command.trimmingCharacters(in: .whitespaces).isEmpty else {
            throw ComputerError.invalid("shell needs a command.")
        }
        let timeout = min(max(p["timeoutSeconds"]?.doubleValue ?? configuration.shellDefaultTimeout, 1), configuration.shellMaxTimeout)
        var env = ProcessInfo.processInfo.environment
        env["PAGER"] = "cat"
        env["GIT_PAGER"] = "cat"
        env["TERM"] = "dumb"
        env["NO_COLOR"] = "1"
        env["ACORN_COMPUTER"] = "1"
        let r = try await ProcessRunner.run(executable: configuration.shellPath, arguments: ["-lc", command],
                                            workingDirectory: configuration.homeDirectory, environment: env,
                                            timeout: timeout, outputLimit: configuration.shellOutputLimit)
        if r.cancelled { throw CancellationError() }
        var stdout = String(decoding: r.stdout, as: UTF8.self)
        var stderr = String(decoding: r.stderr, as: UTF8.self)
        if r.stdoutTruncated { stdout += "\n[output truncated at \(configuration.shellOutputLimit / 1024) KB]" }
        if r.stderrTruncated { stderr += "\n[output truncated at \(configuration.shellOutputLimit / 1024) KB]" }
        if r.timedOut { stderr += (stderr.isEmpty ? "" : "\n") + "[stopped after \(Int(timeout)) s timeout]" }
        return ["exitCode": .int(Int(r.exitCode)), "stdout": .string(stdout), "stderr": .string(stderr),
                "timedOut": .bool(r.timedOut)]
    }

    /// Runs AppleScript in an `osascript` child process: off the main thread, with a timeout,
    /// and killable by Stop. (NSAppleScript is main-thread only and can't be interrupted.)
    private func appleScript(_ p: [String: JSONValue]) async throws -> JSONValue {
        guard let script = p["script"]?.stringValue, !script.trimmingCharacters(in: .whitespaces).isEmpty else {
            throw ComputerError.invalid("applescript needs a script.")
        }
        let language = p["language"]?.stringValue?.lowercased() == "javascript" ? "JavaScript" : "AppleScript"
        let timeout = min(max(p["timeoutSeconds"]?.doubleValue ?? configuration.appleScriptTimeout, 1), configuration.shellMaxTimeout)
        let r = try await ProcessRunner.run(executable: "/usr/bin/osascript", arguments: ["-l", language, "-"],
                                            stdin: Data(script.utf8), workingDirectory: configuration.homeDirectory,
                                            timeout: timeout, outputLimit: configuration.shellOutputLimit)
        if r.cancelled { throw CancellationError() }
        if r.timedOut {
            throw ComputerError(.timeout, "The AppleScript did not finish within \(Int(timeout)) s.",
                                hint: "A dialog may be waiting for the user, or the target app is busy.")
        }
        let output = String(decoding: r.stdout, as: UTF8.self).trimmingCharacters(in: .newlines)
        let err = String(decoding: r.stderr, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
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
        if expanded.hasPrefix("/") { return (expanded as NSString).standardizingPath }
        return ((configuration.homeDirectory as NSString).appendingPathComponent(expanded) as NSString).standardizingPath
    }

    private func readFile(_ p: [String: JSONValue]) throws -> JSONValue {
        guard let raw = p["path"]?.stringValue, !raw.isEmpty else { throw ComputerError.invalid("read_file needs a path.") }
        let path = resolvePath(raw)
        var isDir: ObjCBool = false
        guard FileManager.default.fileExists(atPath: path, isDirectory: &isDir) else {
            throw ComputerError(.notFound, "No file at \(path).")
        }
        guard !isDir.boolValue else {
            throw ComputerError.invalid("\(path) is a folder. Use shell with ls to list it.")
        }
        let attrs = try? FileManager.default.attributesOfItem(atPath: path)
        let size = (attrs?[.size] as? NSNumber)?.intValue ?? 0
        guard size <= configuration.readFileLimit else {
            throw ComputerError(.tooLarge, "\(path) is \(ByteCountFormatter.string(fromByteCount: Int64(size), countStyle: .file)); the limit is \(ByteCountFormatter.string(fromByteCount: Int64(configuration.readFileLimit), countStyle: .file)).",
                                hint: "Read part of it with shell (head, tail, sed -n).")
        }
        do {
            let data = try Data(contentsOf: URL(fileURLWithPath: path))
            return ["path": .string(path), "size": .int(data.count), "contentBase64": .string(data.base64EncodedString())]
        } catch {
            throw ComputerError(.failed, "Could not read \(path): \(error.localizedDescription)",
                                hint: "If this is a protected folder (Desktop, Documents, Downloads), macOS may ask the user first.")
        }
    }

    private func writeFile(_ p: [String: JSONValue]) throws -> JSONValue {
        guard let raw = p["path"]?.stringValue, !raw.isEmpty else { throw ComputerError.invalid("write_file needs a path.") }
        guard let b64 = p["contentBase64"]?.stringValue else { throw ComputerError.invalid("write_file needs contentBase64.") }
        guard b64.count / 4 * 3 <= configuration.writeFileLimit + 3 else {
            throw ComputerError(.tooLarge, "The content is larger than the \(configuration.writeFileLimit / 1024 / 1024) MB limit.")
        }
        guard let data = Data(base64Encoded: b64, options: .ignoreUnknownCharacters) else {
            throw ComputerError.invalid("contentBase64 is not valid base64.")
        }
        let path = resolvePath(raw)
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

/// Running requests, for `computer.cancel` and Stop.
private final class RunningTasks: @unchecked Sendable {
    private let lock = NSLock()
    private var cancels: [String: @Sendable () -> Void] = [:]

    func add(_ id: String, cancel: @escaping @Sendable () -> Void) { lock.withLock { cancels[id] = cancel } }
    func remove(_ id: String) { _ = lock.withLock { cancels.removeValue(forKey: id) } }
    func cancel(_ id: String) { lock.withLock { cancels[id] }?() }
    func cancelAll() {
        let all = lock.withLock { Array(cancels.values) }
        all.forEach { $0() }
    }
}
#endif
