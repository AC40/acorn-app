import Foundation
import Testing
@testable import AcornUI
import AcornKit
import AcornFixtures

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
        #expect(rows[1].id == "t1")
        guard case .item(let answer, let answerAvatar, _) = rows[2] else { Issue.record("no answer row"); return }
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

    private func change(_ id: String, _ seq: Int, _ from: String, _ to: String, _ mode: String = "native") -> Item {
        func brain(_ model: String) -> JSONValue { ["kind": "acp", "agentId": "claude-acp", "model": .string(model)] }
        return Item(id: id, threadId: "t", seq: seq, kind: .handoff, author: Author(type: .system), createdAt: item(id, seq, .handoff).createdAt, status: .done, text: id,
                    data: ["fromBrain": brain(from), "toBrain": brain(to), "mode": .string(mode)])
    }

    private func summary(_ id: String, _ seq: Int, reason: String = "switch") -> Item {
        Item(id: id, threadId: "t", seq: seq, kind: .compaction, author: Author(type: .system), createdAt: item(id, seq, .compaction).createdAt, status: .done, text: id,
             data: ["reason": .string(reason)])
    }

    private func message(_ id: String, _ seq: Int, _ status: ItemStatus) -> Item {
        Item(id: id, threadId: "t", seq: seq, kind: .userMessage, author: Author(type: .user), createdAt: item(id, seq, .userMessage).createdAt, status: status, text: id)
    }

    private func changes(_ items: [Item]) -> [String] {
        ThreadLayout.rows(for: items).compactMap {
            guard case .brainSwitch(let c) = $0 else { return nil }
            return "\(c.data.fromBrain.model ?? "") > \(c.data.toBrain.model ?? "") \(c.data.mode.rawValue) \(c.summary ?? "-")"
        }
    }

    @Test func switchesWithNothingBetweenThemAreOne() {
        let items = [item("u", 1, .userMessage), change("h1", 2, "opus", "fable"), change("h2", 3, "fable", "sonnet")]
        #expect(changes(items) == ["opus > sonnet native -"])
        let rows = ThreadLayout.rows(for: items)
        #expect(rows.map(\.id) == ["u", "h1"])
        #expect(rows[1].contains(itemId: "h2") && rows[1].lastSeq == 3)
    }

    @Test func aMessageCommitsTheSwitchBeforeIt() {
        let items = [change("h1", 1, "opus", "fable"), item("u", 2, .userMessage), change("h2", 3, "fable", "sonnet")]
        #expect(changes(items) == ["opus > fable native -", "fable > sonnet native -"])
        #expect(changes([items[0], message("u", 2, .queued), items[2]]) == ["opus > sonnet native -"])
        #expect(changes([items[0], message("u", 2, .cancelled), items[2]]) == ["opus > sonnet native -"])
    }

    @Test func workThatIsNotShownCommitsASwitchToo() {
        var display = ThreadDisplay()
        display.toolCalls = .hidden
        let rows = ThreadLayout.rows(for: [change("h1", 1, "opus", "fable"), item("c", 2, .toolCall), change("h2", 3, "fable", "sonnet")], display: display)
        #expect(rows.map(\.id) == ["h1", "h2"])
    }

    @Test func aSwitchThereAndBackShowsNothingUnlessTheSessionIsNew() {
        #expect(changes([change("h1", 1, "opus", "fable"), change("h2", 2, "fable", "opus")]).isEmpty)
        #expect(changes([summary("s1", 1), change("h1", 2, "opus", "x", "summary"), summary("s2", 3), change("h2", 4, "x", "opus", "transcript")])
            == ["opus > opus summary s2"])
    }

    @Test func theSummaryOfASwitchHasNoLineOfItsOwn() {
        let rows = ThreadLayout.rows(for: [summary("s", 1), change("h", 2, "opus", "x", "summary"), summary("full", 3, reason: "context_limit")])
        #expect(rows.map(\.id) == ["h", "full"])
        #expect(rows[0].contains(itemId: "s"))
    }

    @Test func aStandInIsNeverFolded() {
        let rows = ThreadLayout.rows(for: [change("h1", 1, "opus", "fable"), change("f", 2, "fable", "x", "fallback"), change("e", 3, "x", "fable", "fallback_end")])
        #expect(rows.map(\.id) == ["h1", "f", "e"])
    }

    private func approval(_ id: String, _ seq: Int, bot: String = "b", kind: String = "execute", state: String = "pending") -> Item {
        var i = item(id, seq, .approval)
        i = Item(id: id, threadId: "t", seq: seq, kind: .approval, author: Author(type: .system), createdAt: i.createdAt, status: .streaming, text: id,
                 data: ["id": .string(id), "botId": .string(bot), "threadId": "t", "title": "x", "kind": .string(kind), "state": .string(state), "createdAt": "2026-12-01T09:00:00Z"])
        return i
    }

    @Test func waitingRequestsOfOneBotAreOneCard() {
        let items = [item("c1", 1, .toolCall), approval("a1", 2), item("c2", 3, .toolCall), approval("a2", 4), approval("q", 5, kind: "question"),
                     approval("other", 6, bot: "z"), approval("done", 7, state: "allowed")]
        let rows = ThreadLayout.rows(for: items)
        #expect(rows.map(\.id) == ["work-c1", "approvals-b", "q", "other", "done"])
        guard case .approvals(let stack) = rows[1] else { Issue.record("no stack"); return }
        #expect(stack.map(\.id) == ["a1", "a2"])
        #expect(rows[1].contains(itemId: "a1"))
        let one = ThreadLayout.rows(for: [approval("a1", 2, state: "allowed"), item("m", 3, .assistantMessage), approval("a2", 4)])
        #expect(one.map(\.id) == ["a1", "m", "a2"])
    }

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

    private func event(_ id: String, _ seq: Int, _ kind: ItemKind, turn: String? = nil, status: ItemStatus = .done) -> Item {
        var i = item(id, seq, kind)
        i.turnId = turn
        i.status = status
        i.data = switch kind {
        case .userMessage: .object(["source": .object(["kind": .string("email"), "from": .string("Lena")])])
        case .routineRun: .object(["routineId": .string("r"), "routineName": .string("N")])
        case .botMessage: .object(["fromBotId": .string("a"), "toBotId": .string("b"), "direction": .string("in")])
        default: i.data
        }
        return i
    }

    @Test func eventsInARowAreOneRow() {
        let rows = ThreadLayout.rows(for: [
            event("e1", 1, .userMessage), event("e2", 2, .userMessage), event("r", 3, .routineRun),
            item("a", 4, .assistantMessage), event("b", 5, .botMessage), item("u", 6, .userMessage),
        ])
        #expect(rows.map(\.id) == ["e1", "a", "b", "u"])
        guard case .events(let group) = rows[0], case .events(let one) = rows[2] else { Issue.record("no events"); return }
        #expect(group.map(\.id) == ["e1", "e2", "r"] && one.count == 1)
        #expect(rows[0].contains(itemId: "e2") && rows[0].lastSeq == 3 && !rows[0].isQuestion && rows[3].isQuestion)
        #expect(ThreadEvent.summary(group) == "2 emails · 1 routine ran")
        #expect(ThreadEvent.summary(group + one) == "4 events")
    }

    @Test func whatNeedsAnEyeStandsAlone() {
        let rows = ThreadLayout.rows(for: [
            event("r1", 1, .routineRun), event("r2", 2, .routineRun, status: .error), event("r3", 3, .routineRun), event("r4", 4, .routineRun, status: .queued),
        ])
        #expect(rows.map(\.id) == ["r1", "r2", "r3", "r4"])
    }

    @Test func runsThatFoundNothingFoldTheirSteps() {
        func run(_ n: Int, _ answer: String) -> [Item] {
            var call = item("c\(n)", n * 10 + 1, .toolCall), said = item("a\(n)", n * 10 + 2, .assistantMessage), end = item("s\(n)", n * 10 + 3, .turnSummary)
            (call.turnId, said.turnId, end.turnId, said.text) = ("t\(n)", "t\(n)", "t\(n)", answer)
            return [event("r\(n)", n * 10, .routineRun, turn: "t\(n)"), call, said, end]
        }
        let quiet = ThreadLayout.rows(for: run(1, "NOTHING_TO_REPORT") + run(2, "NOTHING_TO_REPORT\n"))
        #expect(quiet.map(\.id) == ["r1"])
        guard case .events(let events) = quiet.first else { Issue.record("no events"); return }
        #expect(events.map(\.foundNothing) == [true, true])
        #expect(ThreadLayout.rows(for: run(1, "Two flights got cheaper.")).map(\.id) == ["r1", "work-c1", "a1", "s1"])
    }

    @Test func theChatStartsAnewAfterAnAnswerFromBeside() {
        var beside = item("a", 1, .assistantMessage)
        beside.data = .object(["routine": .object(["id": .string("r"), "name": .string("N")])])
        let rows = ThreadLayout.rows(for: [beside, item("b", 2, .assistantMessage), item("c", 3, .assistantMessage)])
        let avatars = rows.map { if case .item(_, let shows, _) = $0 { shows } else { false } }
        #expect(avatars == [true, true, false])
    }

    @Test func blanksInAnExampleAreFound() {
        #expect(RoutineEditor.hasBlanks("News about [your topic]."))
        #expect(!RoutineEditor.hasBlanks("See [the docs](https://example.com) and [1]."))
    }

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
        let days = rows.compactMap { if case .time(let d) = $0 { return d } else { return nil } }
        #expect(days == [items[4].createdAt, items[8].createdAt])
        #expect(rows.count == 12 + 2)
    }

    @Test func theTimeStandsAfterAPauseAndAtTheStart() {
        let start = Date(timeIntervalSince1970: 1_796_122_800)
        func said(_ seq: Int, _ minutes: Double) -> Item {
            Item(id: "m\(seq)", threadId: "t", seq: seq, kind: .userMessage, author: Author(type: .user), createdAt: start.addingTimeInterval(minutes * 60), status: .done, text: "x")
        }
        let items = [said(1, 0), said(2, 1), said(3, 20), said(4, 90)]
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = .gmt
        #expect(ThreadLayout.rows(for: items, isWhole: true, calendar: calendar) == [
            .time(items[0].createdAt), .item(items[0], showsAvatar: false, continues: true), .item(items[1], showsAvatar: false),
            .item(items[2], showsAvatar: false), .time(items[3].createdAt), .item(items[3], showsAvatar: false),
        ])
        #expect(ThreadLayout.rows(for: items, calendar: calendar).first == .item(items[0], showsAvatar: false, continues: true))
    }

    @Test func theServerTakesAMessageWithoutChangingTheRows() {
        let start = Date(timeIntervalSince1970: 1_796_122_800)
        func said(_ id: String, _ seq: Int, _ minutes: Double) -> Item {
            Item(id: id, threadId: "t", seq: seq, kind: .userMessage, author: Author(type: .user), createdAt: start.addingTimeInterval(minutes * 60), status: .done, text: "x",
                 data: .object(["clientId": .string("c\(seq)")]))
        }
        let earlier = said("m1", 1, 0), sending = said("local-c2", 2, 90), taken = said("m2", 2, 90)
        #expect(sending.isLocal && !taken.isLocal)
        #expect(sending.idKeptWhenSent == taken.idKeptWhenSent)
        #expect(sending.isSentOrUnsentMessage && taken.isSentOrUnsentMessage)
        let before = ThreadLayout.rows(for: [earlier, sending]), after = ThreadLayout.rows(for: [earlier, taken])
        #expect(before.map(\.id) == after.map(\.id))
        #expect(before.contains(.time(sending.createdAt)))
    }

    @Test func aLongThreadCostsNoMoreForEachItem() {
        let kinds: [ItemKind] = [.userMessage, .thinking, .toolCall, .toolCall, .thinking, .toolCall, .assistantMessage, .turnSummary]
        let items = (0..<4000).map { item("i\($0)", $0 + 1, kinds[$0 % kinds.count], seconds: 3) }
        let start = Array(items.prefix(500))
        #expect(ThreadLayout.rows(for: items).count > 1000)
        let short = fastest { _ = ThreadLayout.rows(for: start) }, long = fastest { _ = ThreadLayout.rows(for: items) }
        #expect(long < short * 24, "\(short) for 500 items, \(long) for 4000")
    }

    @Test func eachMemberOfAGroupIsNamedWhereTheirRunStarts() {
        func by(_ i: Item, _ bot: String) -> Item { var i = i; i.author = Author(type: .bot, id: bot, name: bot.capitalized); return i }
        let items = [
            item("u", 1, .userMessage),
            by(item("pt", 2, .thinking), "pac"), by(item("pa", 3, .assistantMessage), "pac"),
            by(item("st", 4, .thinking), "shopper"), by(item("sa", 5, .assistantMessage), "shopper"), by(item("sa2", 6, .assistantMessage), "shopper"),
            by(item("bt", 7, .thinking), "studybro"), by(item("bc", 8, .toolCall), "studybro"),
            by(item("ba", 9, .assistantMessage), "studybro"),
        ]
        let rows = ThreadLayout.rows(for: items)
        let named: [(String, Bool)] = rows.compactMap { row in
            switch row {
            case .item(let i, let a, _): return (i.id, a)
            case .thoughts(let list, let a), .work(let list, let a): return (list[0].id, a)
            default: return nil
            }
        }
        #expect(named.map(\.0) == ["u", "pt", "pa", "st", "sa", "sa2", "bt", "bc", "ba"])
        #expect(named.map(\.1) == [false, true, false, true, false, false, true, false, false])
    }

    @Test func aFormerMemberKeepsTheirName() {
        let standIn = Fixtures.bots[0]
        let row = ThreadRowView(row: .time(Date()), bot: standIn, authors: ["here": Fixtures.bots[1]])
        var gone = item("g", 1, .assistantMessage)
        gone.author = Author(type: .bot, id: "gone", name: "Studybro")
        let author = row.author(of: gone)
        #expect(author.name == "Studybro")
        #expect(author.id == "gone")
        #expect(author.avatar != standIn.avatar)
        #expect(ThreadRowView(row: .time(Date()), bot: standIn).author(of: gone) == standIn)
    }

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
        let row = ThreadRow.time(Date(timeIntervalSince1970: 0))
        #expect(ThreadRowView(row: row, bot: bot.forRows) == ThreadRowView(row: row, bot: busy.forRows))
        var renamed = busy
        renamed.name = "C"
        #expect(bot.forRows != renamed.forRows)
    }
}
