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
    }

    /// Models write numbers as text, and a pid as a number.
    @Test func paramsInAnotherType() throws {
        #expect(try ComputerCommand(.click, ["x": "12.6", "y": " 3 ", "count": "1.6"]) == .click(.init(x: 12.6, y: 3), button: .left, count: 2))
        #expect(try ComputerCommand(.shell, ["command": 42, "timeoutSeconds": "5"]) == .shell("42", timeout: 5))
        #expect(try ComputerCommand(.uiTree, ["app": 713]) == .uiTree(app: "713", window: nil, maxDepth: 25, maxNodes: 400))
    }

    /// A bot can send any number; none may end the app.
    @Test func hugeNumbersAreNoCrash() throws {
        #expect(try ComputerCommand(.click, ["x": 1, "y": 1, "count": "1e300"]) == .click(.init(x: 1, y: 1), button: .left, count: 3))
        #expect(try ComputerCommand(.click, ["x": 1, "y": 1, "count": "nan"]) == .click(.init(x: 1, y: 1), button: .left, count: 1))
        #expect(try ComputerCommand(.shell, ["command": 1e300]) == .shell("1e+300", timeout: 60))
        #expect(try ComputerCommand(.scroll, ["x": 1, "y": 1, "dx": 300, "dy": -1e300]) == .scroll(.init(x: 1, y: 1), dx: 300, dy: -20_000))
        #expect(try ComputerCommand(.shell, ["command": "ls", "timeoutSeconds": 1e300]) == .shell("ls", timeout: 600))
        #expect(try ComputerCommand(.click, ["x": 1e30, "y": 1]).summary.hasPrefix("Clicked at 1e+30"))
        #expect(throws: ComputerError.self) { try ComputerCommand(.click, ["x": "nan", "y": 1]) }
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
        // The middle of the pixel, 2560 / 1568 points for each.
        #expect(abs(p.x - (-2560 + 100.5 * 2560 / 1568)) < 0.01 && abs(p.y - (-129 + 50.5 * 2560 / 1568)) < 0.01)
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
