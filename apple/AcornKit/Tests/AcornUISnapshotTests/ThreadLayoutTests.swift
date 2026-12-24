import Foundation
import Testing
@testable import AcornUI
import AcornKit

@MainActor
@Suite("Thread layout")
struct ThreadLayoutTests {
    private func item(_ id: String, _ seq: Int, _ kind: ItemKind, seconds: Double = 2) -> Item {
        let start = Date(timeIntervalSince1970: 1_800_000_000 + Double(seq) * 10)
        return Item(id: id, threadId: "t", seq: seq, kind: kind, author: Author(type: kind == .userMessage ? .user : .bot),
                    createdAt: start, updatedAt: start.addingTimeInterval(seconds), status: .done, text: id)
    }

    @Test func thoughtsInARowAreOneRow() {
        var display = ThreadDisplay()
        display.toolCalls = .hidden
        let items = [
            item("u", 1, .userMessage),
            item("t1", 2, .thinking), item("c1", 3, .toolCall),
            item("t2", 4, .thinking), item("c2", 5, .toolCall),
            item("t3", 6, .thinking),
            item("a", 7, .assistantMessage),
        ]
        let rows = ThreadLayout.rows(for: items, display: display)
        #expect(rows.count == 3)
        guard case .thoughts(let thoughts, let avatar) = rows[1] else { Issue.record("no thoughts row"); return }
        #expect(thoughts.map(\.id) == ["t1", "t2", "t3"])
        #expect(avatar)
        // The row keeps the first thought's id while more join it.
        #expect(rows[1].id == "t1")
        guard case .item(let answer, let answerAvatar) = rows[2] else { Issue.record("no answer row"); return }
        #expect(answer.id == "a")
        #expect(!answerAvatar)
    }

    @Test func thinkingBetweenVisibleToolCallsStaysInTheWorkGroup() {
        let items = [item("c1", 1, .toolCall), item("t1", 2, .thinking), item("c2", 3, .toolCall)]
        let rows = ThreadLayout.rows(for: items)
        #expect(rows.count == 1)
        guard case .work(let work, _) = rows[0] else { Issue.record("no work row"); return }
        #expect(work.count == 3)
    }

    private func approval(_ id: String, _ seq: Int, bot: String = "b", kind: String = "execute", state: String = "pending") -> Item {
        var i = item(id, seq, .approval)
        i = Item(id: id, threadId: "t", seq: seq, kind: .approval, author: Author(type: .system), createdAt: i.createdAt, status: .streaming, text: id,
                 data: ["id": .string(id), "botId": .string(bot), "threadId": "t", "title": "x", "kind": .string(kind), "state": .string(state), "createdAt": "2026-12-01T09:00:00Z"])
        return i
    }

    /// Waiting requests of one bot are one card, at the place of the last.
    @Test func waitingRequestsOfOneBotAreOneCard() {
        let items = [item("c1", 1, .toolCall), approval("a1", 2), item("c2", 3, .toolCall), approval("a2", 4), approval("q", 5, kind: "question"),
                     approval("other", 6, bot: "z"), approval("done", 7, state: "allowed")]
        let rows = ThreadLayout.rows(for: items)
        #expect(rows.map(\.id) == ["work-c1", "approvals-b", "q", "other", "done"])
        guard case .approvals(let stack) = rows[1] else { Issue.record("no stack"); return }
        #expect(stack.map(\.id) == ["a1", "a2"])
        #expect(rows[1].contains(itemId: "a1"))
        // One left: a card of its own, in its place.
        let one = ThreadLayout.rows(for: [approval("a1", 2, state: "allowed"), item("m", 3, .assistantMessage), approval("a2", 4)])
        #expect(one.map(\.id) == ["a1", "m", "a2"])
    }

    /// The steps of a routine run beside the chat stay out of the chat's own
    /// messages; its answer stays in, and other turns are not touched.
    @Test func stepsOfARunBesideTheChatShowAtItsMarker() {
        func turn(_ i: Item, _ t: String) -> Item { var i = i; i.turnId = t; return i }
        var marker = turn(item("run", 1, .routineRun), "T")
        marker.data = .object(["routineId": .string("r"), "routineName": .string("N"), "beside": .bool(true)])
        let items = [
            marker, turn(item("c1", 2, .toolCall), "chat"), turn(item("b1", 3, .toolCall), "T"),
            turn(item("c2", 4, .toolCall), "chat"), turn(item("b2", 5, .thinking), "T"),
            turn(item("a", 6, .assistantMessage), "T"), turn(item("s", 7, .turnSummary), "T"),
        ]
        let rows = ThreadLayout.rows(for: items)
        #expect(rows.count == 3)
        guard case .work(let work, _) = rows[1] else { Issue.record("no work row"); return }
        #expect(work.map(\.id) == ["c1", "c2"])
        #expect(rows[2].contains(itemId: "a"))
    }

    /// Such a run may start background tasks; the turn that reads their
    /// results is a part of it.
    @Test func resultsOfARunBesideTheChatHideTheirSteps() {
        func results(_ beside: Bool) -> [Item] {
            var marker = item("res", 1, .taskResults)
            marker.turnId = "T"
            marker.data = .object(["batchId": .string("b"), "done": .number(1),
                                   "routine": .object(["id": .string("r"), "name": .string("N"), "runId": .string("x"), "beside": .bool(beside)])])
            var step = item("s", 2, .toolCall)
            step.turnId = "T"
            return [marker, step]
        }
        #expect(ThreadLayout.rows(for: results(true)).count == 1)
        #expect(results(true)[0].besideRunId == "x")
        #expect(ThreadLayout.rows(for: results(false)).count == 2)
    }

    /// The chat's answer right after one from beside the chat has its own
    /// avatar, so it is not read as part of the routine's answer.
    @Test func theChatStartsAnewAfterAnAnswerFromBeside() {
        var beside = item("a", 1, .assistantMessage)
        beside.data = .object(["routine": .object(["id": .string("r"), "name": .string("N")])])
        let rows = ThreadLayout.rows(for: [beside, item("b", 2, .assistantMessage), item("c", 3, .assistantMessage)])
        let avatars = rows.map { if case .item(_, let shows) = $0 { shows } else { false } }
        #expect(avatars == [true, true, false])
    }

    @Test func blanksInAnExampleAreFound() {
        #expect(RoutineEditor.hasBlanks("News about [your topic]."))
        #expect(!RoutineEditor.hasBlanks("See [the docs](https://example.com) and [1]."))
    }

    /// Day dividers come where the day changes, also when many items share a day.
    @Test func dayDividersOnlyWhereTheDayChanges() {
        let calendar = Calendar(identifier: .gregorian)
        let start = calendar.date(from: DateComponents(year: 2026, month: 12, day: 1, hour: 9))!
        var items: [Item] = []
        for day in 0..<3 {
            for n in 0..<4 {
                let at = start.addingTimeInterval(Double(day) * 86_400 + Double(n) * 600)
                items.append(Item(id: "m\(day)-\(n)", threadId: "t", seq: items.count + 1, kind: n % 2 == 0 ? .userMessage : .assistantMessage,
                                  author: Author(type: n % 2 == 0 ? .user : .bot), createdAt: at, status: .done, text: "x"))
            }
        }
        let rows = ThreadLayout.rows(for: items, calendar: calendar)
        let days = rows.compactMap { if case .day(let d) = $0 { return d } else { return nil } }
        #expect(days == [calendar.startOfDay(for: items[4].createdAt), calendar.startOfDay(for: items[8].createdAt)])
        #expect(rows.count == 12 + 2)
    }

    /// A long thread is laid out fast: the view does this on every change
    /// (each streamed word). Was ~3 ms for 2000 items in release on the Mac.
    @Test func longThreadLayoutIsFast() {
        var items: [Item] = []
        let kinds: [ItemKind] = [.userMessage, .thinking, .toolCall, .toolCall, .thinking, .toolCall, .assistantMessage, .turnSummary]
        for i in 0..<2000 { items.append(item("i\(i)", i + 1, kinds[i % kinds.count], seconds: 3)) }
        let clock = ContinuousClock()
        var rows: [ThreadRow] = []
        let took = clock.measure { for _ in 0..<10 { rows = ThreadLayout.rows(for: items) } } / 10
        #expect(rows.count > 500)
        // Generous for debug builds and busy machines.
        #expect(took < .milliseconds(60), "ThreadLayout.rows took \(took) for 2000 items")
    }

    /// Rows do not see the bot's status: a status change must not draw
    /// every row of the thread again (`ThreadRowView` is `Equatable`).
    @Test func rowBotIgnoresStatus() throws {
        let json = ##"{"id":"b","handle":"b","name":"B","role":"","avatar":{"colors":["#000000"],"seed":1},"instructions":"","brain":{"kind":"acp","agentId":"a"},"permissions":{},"approvalPreset":"balanced","status":{"state":"idle"},"threadId":"t","createdAt":"2026-12-01T09:00:00Z","updatedAt":"2026-12-01T09:00:00Z","unreadCount":0}"##
        let bot = try AcornJSON.decoder.decode(Bot.self, from: Data(json.utf8))
        var busy = bot
        busy.status = BotStatus(state: .working, detail: "Reading 3 files", currentTurnId: "turn")
        busy.lastItemPreview = "New"
        busy.lastActivityAt = Date()
        busy.unreadCount = 3
        busy.updatedAt = Date()
        #expect(bot.forRows == busy.forRows)
        let row = ThreadRow.day(Date(timeIntervalSince1970: 0))
        #expect(ThreadRowView(row: row, bot: bot.forRows) == ThreadRowView(row: row, bot: busy.forRows))
        var renamed = busy
        renamed.name = "C"
        #expect(bot.forRows != renamed.forRows)
    }
}
