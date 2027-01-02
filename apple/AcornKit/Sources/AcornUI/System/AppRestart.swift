#if os(macOS)
import AcornKit
import AppKit
import OSLog

@MainActor
enum AppRestart {
    static let log = Logger(subsystem: "app.acorn", category: "update")

    /// macOS does not quit an app while a sheet or a panel waits for an answer:
    /// `NSApp.terminate` then just returns, and the app goes on.
    static var isBlocked: Bool { NSApp.map { $0.modalWindow != nil || isBlocked(by: $0.windows) } ?? false }

    static func isBlocked(by windows: [NSWindow]) -> Bool {
        windows.contains { $0.attachedSheet?.preventsApplicationTerminationWhenModal == true }
    }

    static func now(_ app: URL = Bundle.main.bundleURL) throws {
        let opener = opener(pid: ProcessInfo.processInfo.processIdentifier, path: app.path)
        do { try opener.run() } catch { throw failed }
        NSApp.terminate(nil)
        cancelPendingReopen(opener)
        if QuitQuestion.wasDeclined { throw CancellationError() }
        log.error("macOS did not let the app quit for its restart") // stays English
        throw failed
    }

    private static func cancelPendingReopen(_ opener: Process) { opener.terminate() }

    private static var failed: AcornError {
        AcornError(code: "reopen", message: String(localized: "Couldn't reopen Acorn."), hint: String(localized: "Quit it with ⌘Q and open it again. Your draft stays."))
    }

    static func opener(pid: Int32, path: String, open: String = "/usr/bin/open") -> Process {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sh")
        p.arguments = ["-c", "while /bin/kill -0 \"$0\" 2>/dev/null; do sleep 0.1; done; \"$1\" \"$2\"", String(pid), open, path]
        return p
    }
}
#endif
