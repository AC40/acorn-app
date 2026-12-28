#if os(macOS)
import AcornFixtures
import AcornKit
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor @Suite("What stands below a message")
struct MessageActionsTests {
    @Test(arguments: QuickReactions.emoji)
    func reactionsKeepTheirColorsInTheMenu(emoji: String) throws {
        let picture = ReactionPalette.colorPicture(of: emoji)
        #expect(!picture.isTemplate)
        let pixels = try #require(picture.tiffRepresentation.flatMap(NSBitmapImageRep.init(data:)))
        let isColored = (0..<pixels.pixelsWide).contains { x in
            (0..<pixels.pixelsHigh).contains { y in
                guard let c = pixels.colorAt(x: x, y: y)?.usingColorSpace(.deviceRGB), c.alphaComponent > 0.5 else { return false }
                return c.saturationComponent > 0.3
            }
        }
        #expect(isColored)
    }
}
#endif
