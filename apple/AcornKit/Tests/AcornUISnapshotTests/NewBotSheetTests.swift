#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("New bot", .serialized, .alone)
struct NewBotSheetTests {
    @Test func aPastedRoleKeepsTheCursorInItsField() async throws {
        let app = await Stage.app()
        let store = try #require(app.store)
        let window = NSWindow(contentRect: NSRect(x: -20000, y: -20000, width: 720, height: 700), styleMask: [.titled], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: NewBotSheet().environment(app).environment(store))
        defer { window.close() }
        try await until("the role field is there") { role(in: window) != nil }
        let field = try #require(role(in: window))
        #expect(window.makeFirstResponder(field))
        let editor = try #require(field.currentEditor() as? NSTextView)
        let board = NSPasteboard(name: NSPasteboard.Name(UUID().uuidString))
        defer { board.releaseGlobally() }
        board.clearContents()
        board.setString(String(repeating: "Plans the beds for each season and reminds me to water. ", count: 4), forType: .string)
        #expect(editor.readSelection(from: board))
        await Snapshot.spin(0.5)
        #expect(field.window === window)
        #expect(window.firstResponder === editor)
    }

    private func role(in window: NSWindow) -> NSTextField? {
        fields(in: window.contentView).first { $0.placeholderString == "What is it for?" }
    }

    private func fields(in view: NSView?) -> [NSTextField] {
        guard let view else { return [] }
        return (view as? NSTextField).map { [$0] } ?? view.subviews.flatMap { fields(in: $0) }
    }
}
#endif
