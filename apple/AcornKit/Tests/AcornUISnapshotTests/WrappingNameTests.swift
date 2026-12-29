import SwiftUI
import Testing
@testable import AcornUI

@Suite("A name that may take two lines")
struct WrappingNameTests {
    static let english = Locale(identifier: "en_US")

    @Test func oneWordStaysOnOneLine() {
        #expect(WrappingName.lines(of: "Studybro") == ["Studybro"])
        #expect(WrappingName.lines(of: " Studybro ") == ["Studybro"])
        #expect(WrappingName.lines(of: "") == [""])
    }

    @Test func twoLinesBreakBetweenWords() {
        #expect(WrappingName.lines(of: "Chief of staff") == ["Chief of", "staff"])
        #expect(WrappingName.lines(of: "My Bot") == ["My", "Bot"])
        #expect(WrappingName.lines(of: "Co-Pilot") == ["Co-", "Pilot"])
        #expect(WrappingName.lines(of: "Senior Research Assistant Bot") == ["Senior Research", "Assistant Bot"])
    }

    @Test func theFirstLineIsTheLongerOneWhenBothCutsAreEqual() {
        #expect(WrappingName.lines(of: "A B C") == ["A B", "C"])
    }

    @Test func aWordIsCutOnlyAtASyllableAndWithAHyphen() throws {
        for name in ["Researcher", "Marketing", "Studybro"] {
            let lines = try #require(WrappingName.hyphenated(name, locale: Self.english), "\(name) has no place to cut")
            #expect(lines.count == 2 && lines[0].hasSuffix("-") && lines[0].dropLast() + lines[1] == name, "\(name): \(lines)")
        }
        #expect(WrappingName.hyphenated("Studybro", locale: Self.english) == ["Study-", "bro"])
        #expect(WrappingName.hyphenated("Pip", locale: Self.english) == nil)
        #expect(WrappingName.hyphenated("My Bot", locale: Self.english) == nil)
        #expect(WrappingName.hyphenated("Co-Pilot", locale: Self.english) == nil)
    }

    @Test func theTriesGoFromWholeToCut() {
        let one = WrappingName.tries(for: "Marketing", locale: Self.english)
        #expect(one.map(\.lines.count) == [1, 1, 2, 2] && one.map(\.shrinks) == [false, true, true, true])
        let two = WrappingName.tries(for: "Chief Researcher", locale: Self.english)
        #expect(two.first == WrappingName.Try(id: 0, lines: ["Chief Researcher"], shrinks: false))
        #expect(two[1].lines == ["Chief", "Researcher"] && two.last?.lines == ["Chief", "Researcher"])
        #expect(Set(one.map(\.id)).count == one.count && Set(two.map(\.id)).count == two.count)
    }

    #if os(macOS)
    @MainActor @Test func aWordABitTooWideGetsSmallerAndStaysWhole() throws {
        let ink = try Self.ink(of: "Studybro", width: 41)
        #expect(ink.first && !ink.second)
    }

    @MainActor @Test func aWordFarTooWideTakesTwoLines() throws {
        let ink = try Self.ink(of: "Steuerberaterin", width: 41)
        #expect(ink.first && ink.second)
    }

    @MainActor @Test func wordsTakeTwoLinesOnlyWhenOneLineIsTooNarrow() throws {
        let narrow = try Self.ink(of: "Chief of staff", width: 43), wide = try Self.ink(of: "Chief of staff", width: 200)
        #expect(narrow.first && narrow.second)
        #expect(wide.first && !wide.second)
    }

    @MainActor @Test func withRoomItIsAsWideAsItsWordsAtFullSize() throws {
        let name = WrappingName("Studybro").font(.acornBody), text = Text(verbatim: "Studybro").font(.acornBody)
        let drawn = try #require(ImageRenderer(content: name).cgImage), plain = try #require(ImageRenderer(content: text).cgImage)
        #expect(drawn.width == plain.width && drawn.height == plain.height)
    }

    @MainActor private static func ink(of name: String, width: CGFloat) throws -> (first: Bool, second: Bool) {
        let label = WrappingName(name, reservesTwoLines: true).font(.acornMicro).multilineTextAlignment(.center)
        let renderer = ImageRenderer(content: label.foregroundStyle(.black).frame(width: width).background(.white))
        renderer.scale = 2
        let image = try #require(renderer.cgImage)
        let w = image.width, h = image.height
        var pixels = [UInt8](repeating: 255, count: w * h * 4)
        pixels.withUnsafeMutableBytes { p in
            CGContext(data: p.baseAddress, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                      bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)?.draw(image, in: CGRect(x: 0, y: 0, width: w, height: h))
        }
        func dark(_ rows: Range<Int>) -> Bool { rows.contains { y in (0..<w).contains { x in pixels[(y * w + x) * 4] < 128 } } }
        return (dark(0..<h / 2), dark(h / 2..<h))
    }
    #endif
}
