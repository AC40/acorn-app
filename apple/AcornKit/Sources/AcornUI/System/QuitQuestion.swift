#if os(macOS)
import AcornKit
import AppKit

public enum WorkInThisApp: Equatable, Sendable {
    case call(String)
    case recording
    case computer(String)
    case files(Int)
    case backup

    var loss: String {
        switch self {
        case .call(let name): String(localized: "Your call with \(name) ends.")
        case .recording: String(localized: "The recording stops. What is recorded so far stays on this Mac.")
        case .computer(let name): String(localized: "\(name) is using this Mac and has to stop.")
        case .files(let count): count == 1 ? String(localized: "1 file is not uploaded yet.") : String(localized: "\(count) files are not uploaded yet.")
        case .backup: String(localized: "A backup is still being copied.")
        }
    }
}

extension AppModel {
    var workInThisApp: [WorkInThisApp] {
        var work: [WorkInThisApp] = []
        if hasLiveCall, let bot = botOnCall { work.append(.call(bot.name)) }
        if recordings.isRecording { work.append(.recording) }
        if let name = root.botUsingThisMac?() { work.append(.computer(name)) }
        if FilesModel.filesOnTheWay > 0 { work.append(.files(FilesModel.filesOnTheWay)) }
        if BackupTransfer.shared.isRunning { work.append(.backup) }
        return work
    }
}

@MainActor
public enum QuitQuestion {
    public private(set) static var wasDeclined = false

    public static func reply(_ app: AppModel?, ask: @MainActor (NSAlert) -> Bool = onScreen) -> NSApplication.TerminateReply {
        let work = app?.workInThisApp ?? []
        wasDeclined = !work.isEmpty && !ask(alert(work))
        return wasDeclined ? .terminateCancel : .terminateNow
    }

    private static func alert(_ work: [WorkInThisApp]) -> NSAlert {
        let alert = NSAlert()
        alert.messageText = String(localized: "Quit Acorn?")
        alert.informativeText = work.map(\.loss).joined(separator: "\n")
        alert.addButton(withTitle: String(localized: "Quit"))
        alert.addButton(withTitle: String(localized: "Cancel"))
        return alert
    }

    public static func onScreen(_ alert: NSAlert) -> Bool {
        NSApp.activate()
        return alert.runModal() == .alertFirstButtonReturn
    }
}
#endif
