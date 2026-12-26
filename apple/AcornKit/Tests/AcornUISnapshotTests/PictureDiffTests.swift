import Foundation
import Testing

/// The comparison itself, on drawn-up pictures: what it must see and what not.
@Suite("Comparison of pictures")
struct PictureDiffTests {
    /// A page with a card and rows of "text": dark strokes with soft edges.
    private func page(rowAt: Int = 40, card: UInt8 = 255, textEnds: Int = 150, soft: UInt8 = 150) -> Picture {
        var p = Picture(width: 200, height: 120, gray: 247)
        p.fill(x: 10..<190, y: 10..<110, card, card, card)
        for row in [rowAt, 80] {
            for x in stride(from: 20, to: row == 80 ? 150 : textEnds, by: 6) {
                p.fill(x: x..<(x + 2), y: row..<(row + 9), 40, 35, 30)
                p.fill(x: (x + 2)..<(x + 3), y: row..<(row + 9), soft, soft, soft)
            }
        }
        return p
    }

    @Test func theSameIsTheSame() {
        #expect(PictureDiff(page(), page()).isSame)
    }

    @Test func softEdgesPass() {
        let d = PictureDiff(page(), page(soft: 158))
        #expect(d.isSame, "\(d.words)")
    }

    @Test func aMovedRowIsSeen() {
        #expect(!PictureDiff(page(), page(rowAt: 41)).isSame)
        #expect(!PictureDiff(page(), page(rowAt: 44)).isSame)
    }

    @Test func aChangedColourIsSeen() {
        #expect(!PictureDiff(page(), page(card: 251)).isSame)
    }

    @Test func aCutTextIsSeen() {
        #expect(!PictureDiff(page(), page(textEnds: 140)).isSame)
    }

    @Test func anotherSizeIsSeen() {
        let d = PictureDiff(page(), Picture(width: 200, height: 121))
        #expect(d.sizeChanged && !d.isSame)
    }

    @Test func aFileKeepsEveryPixel() throws {
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-picture-\(UUID().uuidString).png")
        defer { try? FileManager.default.removeItem(at: file) }
        try #require(page().png).write(to: file)
        let back = try #require(Picture(png: file))
        #expect(PictureDiff(page(), back).isSame)
        let sheet = PictureDiff(page(), page(rowAt: 44)).sheet(page(), page(rowAt: 44))
        #expect(sheet.width == 200 * 3 + 24 && sheet.height == 120)
    }
}
