#if os(macOS)
import AppKit
import Foundation
import os

public enum ScriptedApp: String, Sendable {
    case messages = "com.apple.MobileSMS", notes = "com.apple.Notes"
    var name: String {
        switch self {
        case .messages: "Messages"
        case .notes: "Notes"
        }
    }
}

public protocol ScriptRunner: Sendable {
    func run(_ script: String, _ arguments: [String], app: ScriptedApp) async throws -> String
}

public struct OSAScript: ScriptRunner {
    public init() {}

    public func run(_ script: String, _ arguments: [String], app: ScriptedApp) async throws -> String {
        let p = Process()
        p.executableURL = URL(filePath: "/usr/bin/osascript")
        p.arguments = ["-e", script, "--"] + arguments
        let out = Pipe(), err = Pipe()
        (p.standardOutput, p.standardError, p.standardInput) = (out, err, FileHandle.nullDevice)
        let cancelled = OSAllocatedUnfairLock(initialState: false)
        return try await withTaskCancellationHandler {
            let (text, problem) = try await withCheckedThrowingContinuation { (c: CheckedContinuation<(Data, Data), any Error>) in
                DispatchQueue.global(qos: .userInitiated).async {
                    c.resume(with: Result {
                        try cancelled.withLock {
                            if $0 { throw CancellationError() }
                            try p.run()
                        }
                        let text = try out.fileHandleForReading.readToEnd() ?? Data(), problem = try err.fileHandleForReading.readToEnd() ?? Data()
                        p.waitUntilExit()
                        return (text, problem)
                    })
                }
            }
            try Task.checkCancellation()
            guard p.terminationStatus == 0 else { throw Self.error(String(decoding: problem, as: UTF8.self), app: app) }
            return String(decoding: text, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
        } onCancel: {
            cancelled.withLock {
                $0 = true
                if p.isRunning { p.terminate() }
            }
        }
    }

    static func error(_ text: String, app: ScriptedApp) -> AppleDataError {
        let line = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if line.hasSuffix("(-1743)") {
            return AppleDataError(.permissionDenied, "This Mac does not let Acorn control \(app.name). The user can allow it on this Mac in System Settings › Privacy & Security › Automation › Acorn › \(app.name). Nothing was done.")
        }
        if line.hasSuffix("(-600)") || line.hasSuffix("(-10810)") { return AppleDataError(.failed, "\(app.name) could not be opened on this Mac. Nothing was done.") }
        if line.hasSuffix("(-1712)") { return AppleDataError(.failed, "\(app.name) did not answer. It is not known whether it was done: ask the user to look in \(app.name) before you try again.") }
        let words = line.components(separatedBy: "execution error: ").last?.replacing(#/ \(-?\d+\)$/#, with: "") ?? line
        return AppleDataError(.failed, "\(app.name): \(words)")
    }
}

enum AppleScripts {
    static let newNote = """
    on run {theBody, folderName}
      tell application "Notes"
        if folderName is "" then
          make new note with properties {body:theBody}
        else
          set theFolders to every folder whose name is folderName
          if theFolders is {} then error "There is no folder with this name."
          make new note at (item 1 of theFolders) with properties {body:theBody}
        end if
      end tell
      return "ok"
    end run
    """

    static let sendMessage = """
    on run {theText, chatId, theAddress}
      with timeout of 30 seconds
        tell application "Messages"
          if chatId is not "" then
            send theText to chat id chatId
          else
            set theAccounts to (every account whose service type is iMessage and enabled is true)
            if theAccounts is {} then error "iMessage is not signed in on this Mac."
            send theText to participant theAddress of (item 1 of theAccounts)
          end if
        end tell
      end timeout
      return "ok"
    end run
    """
}
#endif
