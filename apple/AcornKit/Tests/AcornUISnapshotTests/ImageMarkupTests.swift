import CoreGraphics
import Foundation
import Testing
@testable import AcornUI

@Suite("Drawing on a picture")
struct ImageMarkupTests {
    /// Left half blue, right half green, with a black row at the top.
    private func picture(_ w: Int = 200, _ h: Int = 100) -> CGImage {
        let cg = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                           bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
        cg.setFillColor(CGColor(srgbRed: 0, green: 0, blue: 1, alpha: 1))
        cg.fill(CGRect(x: 0, y: 0, width: w / 2, height: h))
        cg.setFillColor(CGColor(srgbRed: 0, green: 1, blue: 0, alpha: 1))
        cg.fill(CGRect(x: w / 2, y: 0, width: w / 2, height: h))
        cg.setFillColor(CGColor(srgbRed: 0, green: 0, blue: 0, alpha: 1))
        cg.fill(CGRect(x: 0, y: h - 10, width: w, height: 10))
        return cg.makeImage()!
    }

    /// The colour at a pixel, counted from the top left.
    private func pixel(_ image: CGImage, _ x: Int, _ y: Int) -> [UInt8] {
        var out = [UInt8](repeating: 0, count: 4)
        let cg = CGContext(data: &out, width: 1, height: 1, bitsPerComponent: 8, bytesPerRow: 4, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                           bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
        cg.draw(image, in: CGRect(x: -x, y: y - image.height + 1, width: image.width, height: image.height))
        return out
    }

    @Test func marksLandWhereTheyWereDrawn() throws {
        var m = ImageMarkup(size: CGSize(width: 200, height: 100))
        m.add(.init(shape: .pen([CGPoint(x: 20, y: 30), CGPoint(x: 60, y: 30)]), ink: .red, width: 8))
        let out = try #require(m.render(on: picture()))
        #expect(out.width == 200 && out.height == 100)
        #expect(pixel(out, 50, 4) == [0, 0, 0, 255], "the top stays the top")
        let red = pixel(out, 40, 30)
        #expect(red[0] > 200 && red[2] < 80)
        #expect(pixel(out, 40, 70) == [0, 0, 255, 255], "not mirrored to the bottom")
    }

    @Test func cropKeepsThePartAndLaterMarksStayInPlace() throws {
        var m = ImageMarkup(size: CGSize(width: 200, height: 100))
        m.add(.init(shape: .crop(CGRect(x: 90, y: 20, width: 60, height: 40))))
        m.add(.init(shape: .box(CGRect(x: 120, y: 30, width: 20, height: 20)), ink: .red, width: 4))
        let out = try #require(m.render(on: picture()))
        #expect(out.width == 60 && out.height == 40)
        #expect(pixel(out, 2, 20) == [0, 0, 255, 255])
        #expect(pixel(out, 20, 5) == [0, 255, 0, 255])
        let edge = pixel(out, 30, 20) // x = 120 of the whole picture
        #expect(edge[0] > 200)
        m.undo()
        m.undo()
        #expect(m.visible == CGRect(x: 0, y: 0, width: 200, height: 100))
        #expect(m.canRedo)
        m.redo()
        #expect(m.visible.width == 60)
    }

    @Test func slipsAreNotMarks() {
        var m = ImageMarkup(size: CGSize(width: 200, height: 100))
        m.add(.init(shape: .crop(CGRect(x: 10, y: 10, width: 2, height: 2))))
        m.add(.init(shape: .arrow(CGPoint(x: 5, y: 5), CGPoint(x: 6, y: 5))))
        m.add(.init(shape: .text("  ", .zero)))
        #expect(m.isEmpty)
        // A crop never reaches out of the picture.
        m.add(.init(shape: .crop(CGRect(x: 150, y: 50, width: 500, height: 500))))
        #expect(m.visible == CGRect(x: 150, y: 50, width: 50, height: 50))
    }

    @Test func textIsUpright() throws {
        var m = ImageMarkup(size: CGSize(width: 200, height: 100))
        // "L": its foot is at the bottom.
        m.add(.init(shape: .text("L", CGPoint(x: 10, y: 20)), ink: .white, width: 10))
        let out = try #require(m.render(on: picture()))
        func white(_ rows: Range<Int>) -> Int { rows.reduce(0) { n, y in n + (10..<50).filter { pixel(out, $0, y)[0] > 200 }.count } }
        #expect(white(20..<50) > 0)
        #expect(white(60..<80) > white(30..<50) + 20, "the foot of the L is wider than its stem")
        let png = try #require(ImageMarkup.encode(out, jpeg: false))
        #expect(ImageMarkup.decode(png, maxSide: 50)?.width == 50)
    }
}
