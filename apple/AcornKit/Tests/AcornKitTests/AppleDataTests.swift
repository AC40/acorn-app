import Foundation
import Testing
@testable import AcornKit

@Suite struct AppleDataTests {
    @Test func overviewAndUnknownValues() throws {
        let json = #"{"devices":[{"deviceId":"d","name":"Mac","platform":"macos","online":true,"awake":true,"lastSeenAt":"2026-03-04T09:00:00Z","kinds":{"messages":{"on":true,"permission":"granted"},"photos":{"on":true,"permission":"granted"},"notes":{"on":true,"permission":"a_new_word"}}}],"bots":{"b":["messages","mail","photos"]}}"#
        let o = try AcornJSON.decoder.decode(AppleOverview.self, from: Data(json.utf8))
        #expect(o.kinds(of: "b") == [.messages] && o.kinds(of: "x").isEmpty)
        #expect(o.devices(with: .messages).map(\.name) == ["Mac"] && o.devices(with: .notes).isEmpty && !o.devices[0][.health].on)
    }

    @Test func messages() throws {
        let e = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(#"{"type":"apple.updated","data":{"devices":[],"bots":{}},"seq":0}"#.utf8))
        #expect(e.event == .appleUpdated(AppleOverview()))
        let r = String(decoding: try ClientMessage.computerResponse(ComputerResponse(requestId: "r", ok: false, result: nil, error: "no", code: "kind_off")).encoded(), as: UTF8.self)
        #expect(r.contains(#""code":"kind_off""#))
        #expect(ToolTitle.display(title: "calendar_events", server: "acorn", tool: "calendar_events").title == "Look at your calendar")
    }
}
