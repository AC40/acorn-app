import Foundation
import SwiftUI
import Testing
@testable import AcornUI
import AcornKit
import AcornFixtures
#if os(macOS)
import AppKit
#endif

@MainActor
@Suite("Requests on a page", .serialized)
struct ApprovalStackTests {
    static func req(_ id: String, _ more: [String: Any] = [:]) throws -> ApprovalRequest {
        var j: [String: Any] = ["id": id, "botId": "b1", "threadId": "t1", "title": "Run a command", "kind": "execute", "summary": "run \(id)", "preview": "ls",
                                "risk": "low", "options": [], "state": "pending", "createdAt": "2026-12-20T10:00:0\(id.last!)Z"]
        j.merge(more) { $1 }
        return try AcornJSON.decoder.decode(ApprovalRequest.self, from: JSONSerialization.data(withJSONObject: j))
    }

    @Test func aCutPreviewIsReadBeforeItIsAllowed() throws {
        let model = ApprovalStackModel()
        let a = try Self.req("r1"), b = try Self.req("r2")
        #expect(!model.isUnread(a) && model.warning([a, b]) == nil)
        model.hiddenLines["r1"] = 12
        #expect(model.isUnread(a) && !model.isUnread(b))
        #expect(model.warning([a, b]) == "You have not read all of one request.")
        model.toggle(a)
        #expect(model.open == "r1" && !model.isUnread(a) && model.warning([a, b]) == nil)
        model.toggle(a)
        #expect(model.open == nil && !model.isUnread(a))
    }

    @Test func decidedRequestsLeaveAndFailedOnesStay() async throws {
        let model = ApprovalStackModel()
        let list = try [Self.req("r3"), Self.req("r1"), Self.req("r2")]
        #expect(model.waiting(in: list).map(\.id) == ["r1", "r2", "r3"])
        model.toggle(list[1])
        var sent: [String] = []
        await model.decide(model.waiting(in: list), .allowOnce) { a, _ in
            sent.append(a.id)
            if a.id == "r1" { throw AcornError(code: "already_decided", message: "Decided on the iPhone.") }
            if a.id == "r2" { throw AcornError(code: "http_500", message: "No.") }
        }
        #expect(sent == ["r1", "r2", "r3"])
        #expect(model.waiting(in: list).map(\.id) == ["r2"] && model.open == nil)
        #expect(model.error?.code == "http_500" && model.working.isEmpty)
    }

    @Test func onlyOpenPermissionsTakeTheKeys() throws {
        let list = try [Self.req("q0", ["kind": "question"]), Self.req("r1"), Self.req("r2", ["state": "allowed"]), Self.req("r3")]
        #expect(ApprovalKeys.candidates(list) == ["r1", "r3"])
        let keys = ApprovalKeys(holder: "r1")
        #expect(keys.shortcut(.approve, for: "r1") != nil && keys.shortcut(.approve, for: "r2") == nil)
        #expect(keys.hint("Deny", .deny, for: "r1") != "Deny" && keys.hint("Deny", .deny, for: "r2") == "Deny")
    }

    @Test func theRequestWithTheKeysKeepsThemUntilItIsGone() {
        let ring = ApprovalKeyring(), chat = UUID()
        ring.show(.init(id: chat, own: ["a"]))
        ring.show(.init(id: chat, own: ["new", "a"], fromTasks: "t"))
        #expect(ring.holder?.request == "a")
        ring.show(.init(id: chat, own: [], fromTasks: "t"))
        #expect(ring.holder?.request == "t")
        ring.show(.init(id: chat, own: ["later"], fromTasks: "t"))
        #expect(ring.holder?.request == "t")
        ring.read("later", on: chat)
        #expect(ring.holder?.request == "later")
        ring.leave(chat)
        #expect(ring.holder == nil)
    }

    @Test func twoPagesOfAWindowShareOneHolder() {
        let ring = ApprovalKeyring(), chat = UUID(), side = UUID()
        ring.show(.init(id: chat, fromTasks: "t"))
        ring.show(.init(id: side, isBesideChat: true))
        ring.show(.init(id: side, isBesideChat: true, own: ["s"]))
        #expect(ring.holder == .init(page: chat, request: "t"))
        ring.leave(side)
        ring.show(.init(id: side, isBesideChat: true, own: ["s"]))
        #expect(ring.holder == .init(page: side, request: "s"), "the page that the user opens beside the chat")
        ring.show(.init(id: chat, own: ["c"], fromTasks: "t"))
        #expect(ring.holder == .init(page: side, request: "s"))
        ring.read("c", on: chat)
        ring.leave(side)
        ring.show(.init(id: side, isBesideChat: true, own: ["s"]))
        #expect(ring.holder == .init(page: chat, request: "c"))
    }

    @Test func aPageThatIsNotOnHoldsNoKeys() {
        final class Visit { var isOn = true }
        let ring = ApprovalKeyring(), visit = Visit()
        ring.show(.init(id: UUID(), own: ["left"], isOn: { visit.isOn }))
        visit.isOn = false
        ring.show(.init(id: UUID(), own: ["here"]))
        #expect(ring.holder?.request == "here")
    }

    @Test func theRequestOfATaskThatIsShownStaysAndTheNextIsTheNewest() throws {
        let list = try [Self.req("t3"), Self.req("t2"), Self.req("t1")]
        #expect(TaskApprovals.shown(list, last: nil)?.id == "t3")
        #expect(TaskApprovals.shown(list, last: "t1")?.id == "t1")
        #expect(TaskApprovals.shown(list, last: "gone")?.id == "t3")
        #expect(TaskApprovals.shown([], last: nil) == nil)
    }

    @Test func aRequestWithANoteInItDoesNotMoveIntoAStack() throws {
        let list = try [Self.req("r1"), Self.req("r2"), Self.req("r3")]
        #expect(ApprovalGroup.groups(list).map(\.requests.count) == [3])
        #expect(ApprovalGroup.groups(list, apart: ["r1"]).map { $0.requests.map(\.id) } == [["r1"], ["r2", "r3"]])
        let items = try list.enumerated().map { i, a in
            Item(id: "i\(i)", threadId: "t1", seq: i, turnId: nil, kind: .approval, author: Author(type: .system), createdAt: a.createdAt, status: .streaming, text: nil,
                 data: try AcornJSON.decoder.decode(JSONValue.self, from: AcornJSON.encoder.encode(a)))
        }
        func stacked(_ apart: Set<String>) -> [Int] {
            ThreadLayout.rows(for: items, apart: apart).compactMap { if case .approvals(let list) = $0 { list.count } else { nil } }
        }
        #expect(stacked([]) == [3] && stacked(["i1", "r1"]) == [2])
    }

    #if os(macOS)
    nonisolated final class Server: HTTPTransport, @unchecked Sendable {
        private let lock = NSLock()
        private var asked: [String] = []
        var calls: [String] { lock.withLock { asked } }
        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            lock.withLock { asked.append(r.url!.lastPathComponent) }
            return (Data(), HTTPURLResponse(url: r.url!, statusCode: 204, httpVersion: nil, headerFields: nil)!)
        }
    }

    private func window(_ host: NSView) -> NSWindow {
        host.frame = CGRect(x: 0, y: 0, width: 520, height: 700)
        let window = NSWindow(contentRect: host.frame, styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = host
        return window
    }

    private func press(_ modifiers: NSEvent.ModifierFlags, in window: NSWindow) throws -> Bool {
        window.performKeyEquivalent(with: try #require(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: modifiers, timestamp: 0,
            windowNumber: window.windowNumber, context: nil, characters: "\r", charactersIgnoringModifiers: "\r", isARepeat: false, keyCode: 36)))
    }

    @Test func aClickMeantForWhatWasThereBeforeIsIgnored() async throws {
        final class Count { var n = 0 }
        let count = Count()
        func page(_ request: String, _ others: [ApprovalRequest]) -> some View {
            Button { count.n += 1 } label: { Color.red.frame(width: 520, height: 700) }
                .buttonStyle(.plain).keyboardShortcut(.defaultAction)
                .ignoresLateClicks(after: request)
                .approvalKeys(for: others)
                .environment(\.lateClickPause, .seconds(3))
        }
        let host = NSHostingView(rootView: page("r1", [])), size = CGSize(width: 520, height: 700), middle = CGPoint(x: 260, y: 350)
        let window = BarWindow(size: size, styleMask: [.borderless])
        window.contentView = host
        window.setContentSize(size)
        window.orderUnseen()
        defer { window.orderOut(nil) }
        await Snapshot.spin(0.1)
        await window.click(middle)
        #expect(count.n == 0)
        try await until("the key counts at once") { count.n > 0 || (try? press([], in: window)) == true }
        #expect(count.n == 1)
        try await until("the click counts again") { await window.click(middle); return count.n == 2 }
        for next in [page("r2", []), page("r2", [try Self.req("r1")])] {
            let before = count.n
            host.rootView = next
            await Snapshot.spin(0.1)
            await window.click(middle)
            #expect(count.n == before)
            try await until("the click counts again") { await window.click(middle); return count.n > before }
        }
    }

    @Test func theKeysStayWithTheCardTheUserIsAt() async throws {
        let server = Server(), store = AcornStore(account: Fixtures.account, transport: server)
        let old = try Self.req("r1", ["ruleChoices": [["id": "tool", "title": "Commands", "match": ["kind": "execute"]]]]), new = try Self.req("r2", ["botId": "b2"])
        func page(_ list: [ApprovalRequest]) -> some View {
            VStack { ApprovalList(approvals: list) }.approvalKeys(for: list).environment(store).frame(width: 520)
        }
        let host = NSHostingView(rootView: page([old])), window = window(host)
        try await until("the panel opens by its key") { (try? press([.command, .option], in: window)) == true }
        try await until("the panel is open") { server.calls == ["preview"] }
        await Snapshot.spin(0.5)
        let height = host.fittingSize.height
        host.rootView = page([new, old])
        try await until("the new request is on the page") { host.fittingSize.height > height }
        await Snapshot.spin(0.5)
        _ = try press(.command, in: window)
        await Snapshot.spin(0.3)
        #expect(server.calls.filter { $0 != "preview" }.isEmpty)
    }

    @Test(arguments: [nil, "r3"] as [String?]) func theKeyAllowsWhatTheUserReads(open: String?) async throws {
        let server = Server(), store = AcornStore(account: Fixtures.account, transport: server), model = ApprovalStackModel()
        let list = try [Self.req("r1"), Self.req("r2"), Self.req("r3")]
        let host = NSHostingView(rootView: ApprovalStackCard(requests: list, model: model).approvalKeys(for: list).environment(store).frame(width: 520))
        let window = window(host)
        if let open {
            let height = host.fittingSize.height
            model.toggle(list.first { $0.id == open }!)
            try await until("the request is open") { host.fittingSize.height > height }
        }
        try await until("a card takes the key") { (try? press(.command, in: window)) == true }
        try await until("the server is asked") { !server.calls.isEmpty }
        #expect(server.calls == [open ?? "r1"])
    }
    #endif
}
