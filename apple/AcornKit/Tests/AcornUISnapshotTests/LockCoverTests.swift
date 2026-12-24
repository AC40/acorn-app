import AcornFixtures
import AcornKit
import SwiftUI
import Testing
@testable import AcornUI

/// What VoiceOver and other readers of the screen get while Acorn is locked.
/// Each test first finds the words with the lock open: a reader that finds
/// nothing at all proves nothing.
@Suite("Nothing readable behind the lock", .serialized)
struct LockCoverTests {
    private func openLock() async throws -> (LockCover, AppLock) {
        let space = SharedSpace(root: FileManager.default.temporaryDirectory.appendingPathComponent("acorn-lock-\(UUID().uuidString)"))
        space.write(SharedSettings(lock: AppLockSettings(isOn: true, delay: .now)), to: .settings)
        let lock = AppLock(space: space, authenticator: FakeAuthenticator())
        await lock.unlock()
        try #require(!lock.isLocked)
        let cover = LockCover(lock: lock)
        cover.start()
        return (cover, lock)
    }

    /// Waits up to 5 seconds for the words to be there, or gone.
    private func readable(_ word: String, until wanted: Bool, _ read: () async -> [String]) async -> Bool {
        var found = !wanted
        for _ in 0..<50 {
            found = await read().contains { $0.contains(word) }
            if found == wanted { break }
            try? await Task.sleep(for: .milliseconds(100))
        }
        return found
    }

    #if os(iOS)
    private func window(_ scene: UIWindowScene, _ text: String) -> UIWindow {
        let label = UILabel(), page = UIViewController(), w = UIWindow(windowScene: scene)
        label.text = text
        page.view.addSubview(label)
        w.rootViewController = page
        w.isHidden = false
        return w
    }

    /// The labels a reader reaches: "modal" does not count, as it does not
    /// for another window.
    private func labels(_ scene: UIWindowScene) -> [String] {
        func walk(_ v: UIView) -> [String] {
            if v.isHidden || v.accessibilityElementsHidden { return [] }
            return [(v as? UILabel)?.text, v.accessibilityLabel].compactMap { $0 } + v.subviews.flatMap(walk)
        }
        return scene.windows.flatMap(walk)
    }

    @Test func aLockedPhoneHasNoMessagesToRead() async throws {
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let (cover, lock) = try await openLock()
        let chat = window(scene, "private words")
        defer { chat.isHidden = true }
        #expect(await readable("private words", until: true) { labels(scene) })
        lock.lockNow()
        #expect(await !readable("private words", until: false) { labels(scene) })
        // A window that opens while it is locked.
        let late = window(scene, "late words")
        defer { late.isHidden = true }
        #expect(await !readable("late words", until: false) { labels(scene) })
        await lock.unlock()
        #expect(await readable("private words", until: true) { labels(scene) })
        #expect(await readable("late words", until: true) { labels(scene) })
        withExtendedLifetime(cover) {}
    }
    #else
    /// What is still shown in the window, its bars included. A view that is only
    /// covered stays readable, also when it says it is hidden from readers: the
    /// system leaves out only what is really hidden (measured 2026-12-24; look at
    /// the real app with `{"readable":…}` in MacShots, as a test has no app that runs).
    private func shown(_ w: NSWindow) -> [NSView] { w.contentView?.superview?.subviews.filter { !$0.isHidden } ?? [] }

    @Test func aLockedMacShowsNothingButTheLock() async throws {
        _ = NSApplication.shared
        let far = NSRect(x: -9000, y: -9000, width: 900, height: 500)
        let w = NSWindow(contentRect: far, styleMask: [.titled, .closable, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: Text("private words"))
        w.title = "bot in the title"
        w.toolbar = NSToolbar(identifier: "lock-test")
        let bubble = NSWindow(contentRect: far, styleMask: [.borderless], backing: .buffered, defer: false)
        bubble.isReleasedWhenClosed = false
        bubble.contentView = NSHostingView(rootView: Text("words in a popover"))
        w.addChildWindow(bubble, ordered: .above)
        defer { bubble.close(); w.close() }

        let (cover, lock) = try await openLock()
        let before = shown(w), content = try #require(w.contentView)
        #expect(before.contains(content) && before.count > 1, "The content and the bars")
        lock.lockNow()
        NotificationCenter.default.post(name: NSWindow.didUpdateNotification, object: w)
        let locked = shown(w)
        #expect(locked.count == 1 && !before.contains { locked.contains($0) })
        #expect(w.title == "Acorn")
        #expect(bubble.contentView?.isHidden == true)
        // While it is locked the bot gets another name, and the system adds a bar.
        w.title = "new bot in the title"
        let bar = NSView()
        content.superview?.addSubview(bar)
        NotificationCenter.default.post(name: NSWindow.didUpdateNotification, object: w)
        #expect(w.title == "Acorn" && shown(w) == locked)
        await lock.unlock()
        for _ in 0..<50 where shown(w).count == 1 { try? await Task.sleep(for: .milliseconds(20)) }
        #expect(shown(w) == before + [bar])
        #expect(w.title == "new bot in the title" && bubble.contentView?.isHidden == false)
        withExtendedLifetime(cover) {}
    }
    #endif
}
