import AcornFixtures
import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

/// The week view of the routines.
@MainActor
@Suite("Week of routines")
struct RoutineWeekTests {
    /// Thursday to Wednesday in Berlin, with runs of the fixture routines.
    nonisolated static func json(_ ids: [String]) -> String {
        func run(_ i: Int, _ at: String, _ status: String? = nil) -> String {
            let run = status.map { #","run":{"id":"run_\#(at)\#(i)","routineId":"\#(ids[i % ids.count])","startedAt":"\#(at)","status":"\#($0)"}"# } ?? ""
            return #"{"routineId":"\#(ids[i % ids.count])","at":"\#(at)"\#(run)}"#
        }
        let runs = [run(0, "2026-12-24T07:00:00Z", "ok"), run(1, "2026-12-24T07:15:00Z", "error")]
            + (25...30).flatMap { d in [run(0, "2026-12-\(d)T07:00:00Z"), run(1, "2026-12-\(d)T07:15:00Z")] }
            + (0..<5).map { run($0, "2026-12-26T14:0\($0):00Z") }
        let bands = (24...30).map { d in
            #"{"routineId":"\#(ids[ids.count - 1])","first":"2026-12-\#(d)T08:00:00Z","last":"2026-12-\#(d)T16:55:00Z","count":108,"everySeconds":300,"past":false,"failed":0}"#
        }
        return #"{"from":"2026-12-23T23:00:00Z","to":"2026-12-30T23:00:00Z","timezone":"Europe/Berlin","runs":[\#(runs.joined(separator: ","))],"bands":[\#(bands.joined(separator: ","))]}"#
    }

    struct Server: HTTPTransport {
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            guard request.url!.path == "/api/routines/week" else { return try await FixtureTransport().send(request) }
            let ids = Fixtures.decode([Routine].self, "routines").map(\.id)
            return (Data(RoutineWeekTests.json(ids).utf8), HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        }
    }

    @Test func daysLanesAndBands() throws {
        let week = try AcornJSON.decoder.decode(RoutineWeek.self, from: Data(Self.json(["a", "b", "c"]).utf8))
        let plan = RoutineWeekPlan(week)
        #expect(plan.days.count == 7 && plan.often == ["c"])
        #expect(plan.days.allSatisfy { $0.bands.count == 1 })
        let first = plan.days[0].marks
        #expect(first.map(\.minute) == [8 * 60, 8 * 60 + 15], "Times are those of the user's zone")
        #expect(first.map(\.lane) == [0, 1] && first.allSatisfy { $0.lanes == 2 }, "Runs that meet stand side by side")
        let crowd = plan.days[2].marks.suffix(5)
        #expect(crowd.allSatisfy { $0.lanes == 5 } && Set(crowd.map(\.lane)).count == 5)
        #expect(plan.hours.contains(8) && plan.hours.contains(18))
        #expect(RoutineWeekPlan.every(300) == "every 5 minutes" && RoutineWeekPlan.every(3600) == "every hour")
    }

    @Test func lanesAreFreeAgain() {
        func mark(_ m: Int, _ id: String) -> RoutineWeekPlan.Mark {
            .init(entry: .init(routineId: id, at: Date(timeIntervalSince1970: Double(m) * 60)), minute: m)
        }
        let out = RoutineWeekPlan.sideBySide([mark(600, "a"), mark(630, "b"), mark(645, "c"), mark(800, "d")])
        #expect(out.map(\.lane) == [0, 1, 0, 0])
        #expect(out.map(\.lanes) == [2, 2, 2, 1])
        #expect(RoutineWeekPlan.sideBySide([]).isEmpty)
    }
}

@Suite("Pictures of the week of routines", .pictures)
struct RoutineWeekPictures {
    @Test func pictures() async {
        let store = AcornStore(account: Fixtures.account, transport: RoutineWeekTests.Server())
        await Fixtures.load(store, threadsFor: [])
        let app = AppModel(store: store)
        for (name, width) in [("wide", 760.0), ("narrow", 375.0)] {
            await Snapshot.record("\(Snapshot.platform)-routine-week-\(name)", size: CGSize(width: width, height: 900), settle: 0.6) {
                ScrollView { RoutineWeekView(botId: nil) { _ in }.padding(12) }
                    .background(AcornColor.canvas).environment(store).environment(app)
            }
        }
    }
}
