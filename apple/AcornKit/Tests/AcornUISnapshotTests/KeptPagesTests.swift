#if os(macOS)
import AcornFixtures
import AcornKit
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

/// Pages that are put aside in the Mac's window come back as they were.
@MainActor
@Suite("Kept pages", .serialized)
struct KeptPagesTests {
    /// What happened, one word each: "a appears", "a visit", "a left", "a back".
    @MainActor @Observable final class Log {
        @ObservationIgnored var words: [String] = []
        var page = "a"
        var ahead: String?
        /// Something all pages show, and what each of them showed last.
        var number = 0
        @ObservationIgnored var shown: [String: Int] = [:]
        func take() -> [String] { defer { words = [] }; return words }
    }

    struct Page: View {
        var id: String
        var log: Log
        @State private var text = ""
        @State private var visits = 0
        @Environment(\.pageVisit) private var visit

        var body: some View {
            WhileOnShow {
                let _ = log.shown[id] = log.number
                VStack {
                    Text("\(id) \(log.number) \(visits)")
                    TextField("Draft", text: $text)
                }
            }
            .onAppear { log.words.append("\(id) appears") }
            .visitTask(id: 0) { log.words.append("\(id) visit \(visits) \(text)"); visits += 1; text = "draft" }
            .onDisappear { if visit?.isOn ?? true { log.words.append("\(id) left") } }
            .onChange(of: visit?.number) { log.words.append("\(id) back") }
        }
    }

    struct Window: View {
        var log: Log
        @State private var keeper = PageKeeper()
        var body: some View {
            NavigationSplitView { Text("Sidebar") } detail: {
                ZStack {
                    KeptPage(id: log.page) { Page(id: log.page, log: log) }.navigationTitle(log.page)
                    if let ahead = log.ahead { KeptPage(id: ahead, ahead: true) { Page(id: ahead, log: log) } }
                }
                .background { PageStage(keeper: keeper).ignoresSafeArea() }
                .inspector(isPresented: .constant(log.page != "a")) { Text("Details") }
                .environment(\.pageKeeper, keeper)
            }
        }
    }

    private func open(_ log: Log) -> NSWindow {
        _ = NSApplication.shared
        let store = Fixtures.store()
        let w = NSWindow(contentRect: NSRect(x: -32000, y: -32000, width: 1000, height: 600), styleMask: [.titled, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: Window(log: log).environment(store).environment(AppModel(store: store)))
        w.orderBack(nil)
        return w
    }

    /// Time for something that should not happen to happen.
    private func settle() async { try? await Task.sleep(for: .milliseconds(400)) }

    /// What happened, once all of it has, and nothing after it.
    private func words(of log: Log, _ count: Int) async throws -> Set<String> {
        try await until("\(count) things happened") { log.words.count >= count }
        await settle()
        return Set(log.take())
    }

    private func hosts(in v: NSView) -> [NSView] {
        v is PageStage.Floor ? v.subviews : v.subviews.flatMap(hosts)
    }

    @Test func comesBackAsItWasLeft() async throws {
        let log = Log()
        let w = open(log)
        #expect(try await words(of: log, 2) == ["a appears", "a visit 0 "])
        log.page = "b"
        #expect(try await words(of: log, 3) == ["a left", "b appears", "b visit 0 "])
        log.page = "a"
        // With the text it had: it was not started from nothing.
        #expect(try await words(of: log, 4) == ["b left", "a appears", "a back", "a visit 1 draft"])
        let shown = hosts(in: try #require(w.contentView))
        #expect(shown.count == 1)
        #expect(shown.first?.frame == shown.first?.superview?.bounds)
        w.close()
    }

    @Test func showsWhatChangedMeanwhile() async throws {
        let log = Log()
        let w = open(log)
        _ = try await words(of: log, 2)
        log.page = "b"
        _ = try await words(of: log, 3)
        for _ in 0..<5 {
            log.number += 1
            try await until("b shows \(log.number)") { log.shown["b"] == log.number }
        }
        // Nothing is done for a page that nobody sees.
        #expect(log.shown == ["a": 0, "b": 5])
        _ = log.take()
        log.page = "a"
        _ = try await words(of: log, 4)
        #expect(log.shown["a"] == 5)
        w.close()
    }

    /// Nobody looks at a page that is only built: it asks nothing of the server.
    @Test func aPageBuiltAheadWaits() async throws {
        let log = Log()
        let w = open(log)
        _ = try await words(of: log, 2)
        log.ahead = "b"
        try await until("b is built") { log.words.contains("b appears") }
        await settle()
        log.ahead = nil
        #expect(try await words(of: log, 1) == ["b appears"])
        log.page = "b"
        #expect(try await words(of: log, 4) == ["a left", "b appears", "b back", "b visit 0 "])
        w.close()
    }

    /// A new window size reaches a page when it comes back.
    @Test func takesTheSizeOfTheWindow() async throws {
        let log = Log()
        let w = open(log)
        _ = try await words(of: log, 2)
        // Both have the details beside them: page a opens and closes them, and
        // that alone gives every page its size again.
        for page in ["b", "c"] {
            log.page = page
            _ = try await words(of: log, 3)
        }
        w.setContentSize(NSSize(width: 1200, height: 700))
        log.page = "b"
        #expect(try await words(of: log, 4).contains("b back"))
        let shown = hosts(in: try #require(w.contentView))
        #expect(shown.count == 1)
        #expect(shown.first?.frame == shown.first?.superview?.bounds)
        #expect((shown.first?.frame.height ?? 0) > 600)
        w.close()
    }
}
#endif
