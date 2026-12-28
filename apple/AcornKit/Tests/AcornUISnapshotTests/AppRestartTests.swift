#if os(macOS)
import AppKit
import Security
import Testing
@testable import AcornKit
@testable import AcornUI

@MainActor @Suite("The Mac app replaces itself", .serialized)
struct AppRestartTests {
    private func code(_ work: () throws -> Void) -> String? {
        do { try work(); return nil } catch { return (error as? AcornError)?.code }
    }

    private func me() throws -> URL {
        var me: SecCode?, file: SecStaticCode?, path: CFURL?
        try #require(SecCodeCopySelf([], &me) == errSecSuccess)
        try #require(SecCodeCopyStaticCode(#require(me), [], &file) == errSecSuccess)
        try #require(SecCodeCopyPath(#require(file), [], &path) == errSecSuccess)
        return try #require(path) as URL
    }

    @Test func onlyTheSameMakerPasses() throws {
        let me = try me()
        #expect(code { try AppUpdate.checkSigner(of: me) } == nil)
        #expect(code { try AppUpdate.checkSigner(of: URL(fileURLWithPath: "/System/Applications/Calculator.app")) } == "update_signer")
        #expect(code { try AppUpdate.checkSigner(of: URL(fileURLWithPath: "/nowhere/Acorn.app")) } == "update_signer")
    }

    @Test func anAppThatWasReplacedDoesNotBlameTheNewVersion() throws {
        let me = try me()
        #expect(code { try AppUpdate.checkSigner(of: me) { (100_002, nil) } } == "update_self")
    }

    @Test func theFaultNamesItsStep() throws {
        let gone = #expect(throws: AppUpdate.SignerFault.self) { try AppUpdate.ownRule { (100_002, nil) } }
        #expect(gone?.step == "SecCodeCopySelf" && gone?.status == 100_002 && gone?.description.contains("No such file") == true)
        let rule = try AppUpdate.ownRule { var c: SecCode?; return (SecCodeCopySelf([], &c), c) }
        let other = #expect(throws: AppUpdate.SignerFault.self) { try AppUpdate.check(URL(fileURLWithPath: "/System/Applications/Calculator.app"), rule) }
        #expect(other?.step == "SecStaticCodeCheckValidity" && other?.status == errSecCSReqFailed && other?.detail != nil)
    }

    @Test func anOpenSheetStopsTheNewStart() {
        func window() -> NSWindow {
            let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: 200, height: 100), styleMask: [.titled], backing: .buffered, defer: false)
            w.isReleasedWhenClosed = false
            w.alphaValue = 0
            return w
        }
        let main = window(), sheet = window()
        #expect(!AppRestart.isBlocked(by: [main]))
        main.orderBack(nil)
        main.beginSheet(sheet, completionHandler: nil)
        #expect(AppRestart.isBlocked(by: [main]))
        sheet.preventsApplicationTerminationWhenModal = false
        #expect(!AppRestart.isBlocked(by: [main]))
        main.endSheet(sheet)
        main.orderOut(nil)
        #expect(!AppRestart.isBlocked(by: [main]))
    }

    @Test func theUpdateWaitsAndSaysSo() async throws {
        let update = AppUpdate(latest: "0.4.2")
        var blocked = true
        update.isBlocked = { blocked }
        let wait = Task { try await update.waitUntilFree(look: .milliseconds(2)) }
        defer { wait.cancel() }
        let notice = UpdateNotice(found: update, appVersion: "0.4.1", isMac: true) { nil }
        let end = ContinuousClock.now + .seconds(60)
        while !update.isWaiting, .now < end { try await Task.sleep(for: .milliseconds(2)) }
        #expect(notice.stage == .macWaits)
        blocked = false
        try await wait.value
        #expect(!update.isWaiting && notice.stage != .macWaits)
    }

    @Test func theRunningAppKeepsItsFilesUntilNothingBlocks() async throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-replace-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        let running = folder.appendingPathComponent("running"), new = folder.appendingPathComponent("new")
        try Data("old".utf8).write(to: running)
        try Data("new".utf8).write(to: new)
        let update = AppUpdate(latest: "0.4.2")
        var blocked = true
        update.isBlocked = { blocked }
        let replace = Task { try await update.replaceWhenFree(running, with: new, look: .milliseconds(2)) }
        defer { replace.cancel() }
        try await until("it waits") { update.isWaiting }
        #expect(try Data(contentsOf: running) == Data("old".utf8))
        blocked = false
        try await replace.value
        #expect(try Data(contentsOf: running) == Data("new".utf8))
    }
}
#endif
