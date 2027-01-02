#if os(macOS)
import AppKit
import Foundation
import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("The field of an action", .serialized, .alone)
struct ActionEditorTests {
    @Observable final class ActionText {
        var text = "Call Mia"
        @ObservationIgnored var ends: [String?] = []
    }

    private struct ActionInARow: View {
        var action: ActionText
        var body: some View { ActionEditor(text: action.text) { action.ends.append($0) }.frame(width: 300, height: 60) }
    }

    @Test func aNewValueLeavesTheWordsAndTheSelectionOfTheUser() async throws {
        let action = ActionText()
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 300, height: 60), styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: ActionInARow(action: action))
        try await until("the field has the keyboard") { window.firstResponder is NSTextView }
        await Snapshot.spin(1)
        let field = try #require(window.firstResponder as? NSTextView)
        #expect(field.selectedRange() == NSRange(location: 8, length: 0))
        field.insertText(" today", replacementRange: field.selectedRange())
        field.setSelectedRange(NSRange(location: 5, length: 3))
        action.text = "Call Mia at five"
        await Snapshot.spin(1)
        #expect(field.string == "Call Mia today" && field.selectedRange() == NSRange(location: 5, length: 3) && action.ends.isEmpty)
        field.insertText("Tom", replacementRange: field.selectedRange())
        window.makeFirstResponder(nil)
        try await until("the field has ended") { !action.ends.isEmpty }
        action.text = "Call Mia at six"
        await Snapshot.spin(0.2)
        window.contentView = nil
        await Snapshot.spin(0.1)
        #expect(action.ends == ["Call Tom today"])
    }

    @Test func theFieldOfAnActionEndsOnceWithItsWords() async throws {
        var ends: [String?] = []
        let host = NSHostingView(rootView: ActionEditor(text: "Call Mia") { ends.append($0) }.frame(width: 300, height: 60))
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 300, height: 60), styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = host
        func field() async throws -> NSTextView {
            for _ in 0..<100 where !(window.firstResponder is NSTextView) { await Snapshot.spin(0.02) }
            return try #require(window.firstResponder as? NSTextView)
        }
        _ = try await field()
        window.makeFirstResponder(nil)
        let again = try await field()
        #expect(ends.isEmpty)
        await Snapshot.spin(1)
        #expect(again.selectedRange() == NSRange(location: 8, length: 0))
        again.insertText(" today", replacementRange: again.selectedRange())
        window.makeFirstResponder(nil)
        for _ in 0..<100 where ends.isEmpty { await Snapshot.spin(0.02) }
        window.contentView = nil
        await Snapshot.spin(0.1)
        #expect(ends == ["Call Mia today"])
    }
}
#endif
