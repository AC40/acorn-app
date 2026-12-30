#if os(macOS)
import AcornFixtures
import AcornKit
import AppKit
import Testing
@testable import AcornUI

@MainActor
@Suite(.serialized)
struct SendKeyTests {
    private func press(_ app: AppModel, mods: NSEvent.ModifierFlags = .command, sendKey: SendKey = .commandReturn) throws -> Bool {
        let before = UserDefaults.standard.string(forKey: SendKey.storageKey)
        UserDefaults.standard.set(sendKey.rawValue, forKey: SendKey.storageKey)
        defer { UserDefaults.standard.set(before, forKey: SendKey.storageKey) }
        let window = NSWindow(contentRect: .init(x: 0, y: 0, width: 100, height: 100), styleMask: [.titled], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        let event = try #require(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: mods, timestamp: 0, windowNumber: 0,
                                                  context: nil, characters: "\r", charactersIgnoringModifiers: "\r", isARepeat: false, keyCode: 36))
        return MacShortcuts.sendsMessage(event, window: window, app: app)
    }

    @Test func commandReturnInACommentSendsTheMessage() throws {
        let app = AppModel(credentials: InMemoryCredentialStore(), transport: FixtureTransport())
        var sent = 0
        app.composerHasDraft = { true }
        app.composerSendFromComment = { sent += 1; return true }
        #expect(try press(app))
        #expect(sent == 1)
    }

    @Test func theKeyStaysWithTheCardWhenNothingIsWritten() throws {
        let app = AppModel(credentials: InMemoryCredentialStore(), transport: FixtureTransport())
        app.composerHasDraft = { false }
        app.composerSendFromComment = { Issue.record("sent an empty message"); return true }
        #expect(try !press(app))
    }

    @Test func theKeyStaysWithTheCardWhenReturnSends() throws {
        let app = AppModel(credentials: InMemoryCredentialStore(), transport: FixtureTransport())
        app.composerHasDraft = { true }
        app.composerSendFromComment = { Issue.record("sent with the wrong key"); return true }
        #expect(try !press(app, sendKey: .return))
        #expect(try !press(app, mods: []))
    }
}
#endif
