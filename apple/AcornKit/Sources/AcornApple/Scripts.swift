#if os(macOS)
import AppKit
import Foundation
import os

/// Apps that Acorn asks to send or add something.
public enum ScriptedApp: String, Sendable {
    case mail = "com.apple.mail", messages = "com.apple.MobileSMS", notes = "com.apple.Notes"
    var name: String {
        switch self {
        case .mail: "Mail"
        case .messages: "Messages"
        case .notes: "Notes"
        }
    }
}

public protocol ScriptRunner: Sendable {
    /// Runs a script with arguments. The arguments never become part of the script.
    func run(_ script: String, _ arguments: [String], app: ScriptedApp) async throws -> String
}

/// Runs AppleScript in a process of its own, so that an app that hangs can be
/// given up without hanging Acorn.
public struct OSAScript: ScriptRunner {
    public init() {}

    public func run(_ script: String, _ arguments: [String], app: ScriptedApp) async throws -> String {
        let p = Process()
        p.executableURL = URL(filePath: "/usr/bin/osascript")
        // "--": a text that starts with "-" is no option.
        p.arguments = ["-e", script, "--"] + arguments
        let out = Pipe(), err = Pipe()
        (p.standardOutput, p.standardError, p.standardInput) = (out, err, FileHandle.nullDevice)
        // A sent mail cannot be taken back: after a cancel nothing may start.
        let cancelled = OSAllocatedUnfairLock(initialState: false)
        return try await withTaskCancellationHandler {
            let (text, problem) = try await withCheckedThrowingContinuation { (c: CheckedContinuation<(Data, Data), any Error>) in
                DispatchQueue.global(qos: .userInitiated).async {
                    c.resume(with: Result {
                        try cancelled.withLock {
                            if $0 { throw CancellationError() }
                            try p.run()
                        }
                        // Both are short; reading ends when the process does.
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

    /// The error number is the last thing on the line: "… (-1743)".
    static func error(_ text: String, app: ScriptedApp) -> AppleDataError {
        let line = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if line.hasSuffix("(-1743)") {
            return AppleDataError(.permissionDenied, "This Mac does not let Acorn control \(app.name). The user can allow it on this Mac in System Settings › Privacy & Security › Automation › Acorn › \(app.name). Nothing was done.")
        }
        if line.hasSuffix("(-600)") || line.hasSuffix("(-10810)") { return AppleDataError(.failed, "\(app.name) could not be opened on this Mac. Nothing was done.") }
        if line.hasSuffix("(-1712)") { return AppleDataError(.failed, "\(app.name) did not answer. It is not known whether it was done: ask the user to look in \(app.name) before you try again.") }
        // "…: execution error: Something (-2700)": the words are ours or the app's.
        let words = line.components(separatedBy: "execution error: ").last?.replacing(#/ \(-?\d+\)$/#, with: "") ?? line
        return AppleDataError(.failed, "\(app.name): \(words)")
    }
}

/// The scripts. Texts come in as arguments, so no quoting is needed and a
/// text cannot change what a script does.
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

    /// from, subject, text, number of To, number of Cc, then all addresses.
    static let sendMail = """
    on run theArgs
      set {theSender, theSubject, theText} to items 1 thru 3 of theArgs
      set toCount to (item 4 of theArgs) as integer
      set ccCount to (item 5 of theArgs) as integer
      with timeout of 40 seconds
        tell application "Mail"
          if theSender is not "" then
            set known to {}
            repeat with a in accounts
              set theirs to email addresses of a
              if theirs is not missing value then set known to known & theirs
            end repeat
            if known does not contain theSender then error "Mail has no account with this sender address."
          end if
          set m to make new outgoing message with properties {subject:theSubject, content:theText, visible:false}
          tell m
            repeat with i from 6 to (count of theArgs)
              set theAddress to item i of theArgs
              if i < 6 + toCount then
                make new to recipient at end of to recipients with properties {address:theAddress}
              else if i < 6 + toCount + ccCount then
                make new cc recipient at end of cc recipients with properties {address:theAddress}
              else
                make new bcc recipient at end of bcc recipients with properties {address:theAddress}
              end if
            end repeat
          end tell
          if theSender is not "" then set sender of m to theSender
          if not (send m) then error "Mail did not accept the mail."
        end tell
      end timeout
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
