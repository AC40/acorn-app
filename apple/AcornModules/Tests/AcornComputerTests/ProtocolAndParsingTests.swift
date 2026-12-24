#if os(macOS) // AcornComputer is macOS-only; on iOS it is an empty shell.
import CoreGraphics
import Foundation
import Testing
@testable import AcornComputer

@Suite("JSON and protocol types")
struct ProtocolTests {
    @Test func jsonValueRoundTrips() throws {
        let v: JSONValue = ["a": 1, "b": [true, nil, "x", 2.5], "c": ["d": "e"]]
        let data = try JSONEncoder().encode(v)
        let back = try JSONDecoder().decode(JSONValue.self, from: data)
        #expect(back == v)
        #expect(String(decoding: data, as: UTF8.self).contains("\"a\":1"))
        #expect(back["b"]?.arrayValue?.count == 4)
        #expect(JSONValue.string("12.6").intValue == 13)
        #expect(JSONValue.number(3).stringValue == "3")
        #expect(JSONValue(any: ["x": 1, "y": true, "z": NSNull()] as [String: Any]) == ["x": 1, "y": true, "z": nil])
    }

    @Test func decodesComputerRequestAndEncodesResponse() throws {
        let json = #"{"requestId":"r1","botId":"b1","botName":"Nova","action":"click","params":{"x":100,"y":"200","button":"right"}}"#
        let req = try JSONDecoder().decode(ComputerRequest.self, from: Data(json.utf8))
        #expect(req.action == "click")
        #expect(req.params["x"]?.doubleValue == 100)
        #expect(req.params["y"]?.doubleValue == 200)

        let minimal = try JSONDecoder().decode(ComputerRequest.self, from: Data(#"{"requestId":"r2","action":"screenshot"}"#.utf8))
        #expect(minimal.params.isEmpty)

        let resp = ComputerResponse(requestId: "r1", ok: false, result: nil, error: "Nope.")
        let obj = try JSONSerialization.jsonObject(with: JSONEncoder().encode(resp)) as? [String: Any]
        #expect(obj?["ok"] as? Bool == false)
        #expect(obj?["error"] as? String == "Nope.")
        #expect(obj?["result"] is NSNull)
        #expect(resp.message["type"] == "computer.response")

        let caps = ComputerCapabilities(enabled: true, screen: false, accessibility: true, shell: true, appleScript: false, displayName: "Mac")
        let capsObj = try JSONSerialization.jsonObject(with: JSONEncoder().encode(caps)) as? [String: Any]
        #expect(Set(capsObj!.keys) == ["enabled", "screen", "accessibility", "shell", "appleScript", "displayName"])
    }
}

@Suite("Key combo parsing")
struct KeyComboTests {
    private func resolve(_ s: String) throws -> (UInt16, KeyCombo.Modifiers) {
        let c = try KeyCombo.parse(s)
        let r = try #require(c.resolved())
        return (r.keyCode, r.modifiers)
    }

    @Test func parsesCommonCombos() throws {
        #expect(try resolve("cmd+shift+t") == (17, [.command, .shift]))
        #expect(try resolve("Cmd+T") == (17, [.command]))
        #expect(try resolve("enter") == (36, []))
        #expect(try resolve("return") == (36, []))
        #expect(try resolve("esc") == (53, []))
        #expect(try resolve("tab") == (48, []))
        #expect(try resolve("space") == (49, []))
        #expect(try resolve("backspace") == (51, []))
        #expect(try resolve("up") == (126, [.function]))
        #expect(try resolve("cmd+left") == (123, [.command, .function]))
        #expect(try resolve("f5") == (96, [.function]))
        #expect(try resolve("F12") == (111, [.function]))
        #expect(try resolve("ctrl+alt+delete") == (51, [.control, .option]))
        #expect(try resolve("ctrl-c") == (8, [.control]))
        #expect(try resolve("cmd+,") == (43, [.command]))
        #expect(try resolve("cmd++") == (24, [.command, .shift]))
        #expect(try resolve("cmd+plus") == (24, [.command, .shift]))
        #expect(try resolve("option+shift+/") == (44, [.option, .shift]))
    }

    @Test func parsesSequences() throws {
        let seq = try KeyCombo.parseSequence("cmd+a  cmd+c\tenter")
        #expect(seq.count == 3)
        #expect(seq.map(\.description) == ["⌘A", "⌘C", "↩"])
    }

    @Test func rejectsNonsenseWithAHelpfulMessage() {
        #expect(throws: KeyCombo.ParseError.onlyModifiers("cmd+shift")) { try KeyCombo.parse("cmd+shift") }
        #expect(throws: KeyCombo.ParseError.onlyModifiers("shift")) { try KeyCombo.parse("shift") }
        #expect(throws: KeyCombo.ParseError.unknownKey("foo")) { try KeyCombo.parse("cmd+foo") }
        #expect(throws: KeyCombo.ParseError.empty) { try KeyCombo.parseSequence("   ") }
        #expect(throws: (any Error).self) { try KeyCombo.parse("cmd+") }
        let msg = KeyCombo.ParseError.unknownKey("foo").errorDescription ?? ""
        #expect(msg.contains("cmd+shift+t"))
    }

    @Test func usesTheKeyboardLayoutWhenGiven() throws {
        // A German layout has Z where US has Y (key code 16).
        let combo = try KeyCombo.parse("cmd+z")
        let r = try #require(combo.resolved(layout: { $0 == "z" ? (16, false) : nil }))
        #expect(r.keyCode == 16)
        #expect(r.modifiers == [.command])
    }
}

@Suite("Screenshot coordinate math")
struct GeometryTests {
    @Test func retinaLaptopDownscalesTo1568() {
        let g = ScreenGeometry(displayBounds: CGRect(x: 0, y: 0, width: 1512, height: 982), backingScale: 2)
        #expect(g.nativePixelSize == (3024, 1964))
        #expect(g.imageSize == (1568, 1018))
        #expect(abs(g.imagePixelsPerPoint - 1568.0 / 1512.0) < 1e-9)
        // Center of the screenshot is the center of the screen.
        let c = g.screenPoint(imageX: 783.5, imageY: 508.5)
        #expect(abs(c.x - 756) < 1 && abs(c.y - 491) < 1)
        // Corners stay on screen.
        let tl = g.screenPoint(imageX: 0, imageY: 0)
        #expect(tl.x >= 0 && tl.x < 1 && tl.y >= 0 && tl.y < 1)
        let br = g.screenPoint(imageX: 1567, imageY: 1017)
        #expect(br.x <= 1511 && br.x > 1509 && br.y <= 981 && br.y > 979)
    }

    @Test func roundTripsAndRespectsDisplayOrigin() {
        // A 1440p external display left of and above the main one (as on the test Mac).
        let g = ScreenGeometry(displayBounds: CGRect(x: -2560, y: -129, width: 2560, height: 1440), backingScale: 1)
        #expect(g.imageSize == (1568, 882))
        let p = g.screenPoint(imageX: 100, imageY: 50)
        #expect(p.x < 0 && p.y < 0)
        let back = g.imagePoint(screen: p)
        #expect(abs(back.x - 100) < 0.01 && abs(back.y - 50) < 0.01)
        #expect(g.contains(imageX: 1567, imageY: 881))
        #expect(!g.contains(imageX: 1600, imageY: 10))
    }

    @Test func smallScreensAreNotUpscaled() {
        let g = ScreenGeometry(displayBounds: CGRect(x: 0, y: 0, width: 1280, height: 800), backingScale: 1)
        #expect(g.imageSize == (1280, 800))
        #expect(g.imagePixelsPerPoint == 1)
        #expect(g.screenPoint(imageX: 10, imageY: 20) == CGPoint(x: 10.5, y: 20.5))
    }
}
#endif
