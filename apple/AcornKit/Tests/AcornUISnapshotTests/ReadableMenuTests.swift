import CoreGraphics
import Foundation
import Testing
@testable import AcornUI

@Suite("The menu of a long message")
struct ReadableMenuTests {
    private let room = CGSize(width: 370, height: 760)
    private let menu = CGSize(width: 250, height: 340)

    @Test func aLongMessageFillsWhatTheMenuLeaves() {
        let p = HeldPlacement(room: room, top: -900, message: CGSize(width: 370, height: 4000), menu: menu, trailing: false)
        #expect(p.message == CGRect(x: 0, y: 0, width: 370, height: 410))
        #expect(p.menu == CGRect(x: 0, y: 420, width: 250, height: 340))
    }

    @Test func aMessageThatFitsStaysWhereItWas() {
        let p = HeldPlacement(room: room, top: 20, message: CGSize(width: 370, height: 380), menu: menu, trailing: true)
        #expect(p.message == CGRect(x: 0, y: 20, width: 370, height: 380))
        #expect(p.menu.minX == 120 && p.menu.minY == 410)
    }

    @Test func aMessageFarDownMovesUpUntilItsMenuFits() {
        for top in [500, CGFloat.infinity] {
            let p = HeldPlacement(room: room, top: top, message: CGSize(width: 370, height: 380), menu: menu, trailing: false)
            #expect(p.menu.maxY == room.height)
        }
    }

    @Test func aHugeMenuLeavesRoomForTheMessage() {
        let p = HeldPlacement(room: room, top: 0, message: CGSize(width: 370, height: 4000), menu: CGSize(width: 250, height: 2000), trailing: false)
        #expect(p.message.height > room.height * 0.35)
        #expect(p.menu.maxY == room.height)
    }

    @Test func itOpensAtTheLinesThatWereOnScreen() {
        #expect(HeldPlacement.hiddenAbove(top: -900) == 900)
        #expect(HeldPlacement.hiddenAbove(top: 40) == 0)
        #expect(HeldPlacement.hiddenAbove(top: .infinity) == 0)
    }

    @Test func aShortMessageKeepsTheSystemMenu() {
        #expect(!HeldPlacement.isTooLongForTheSystemMenu(200, screen: 874))
        #expect(HeldPlacement.isTooLongForTheSystemMenu(900, screen: 874))
        #expect(!HeldPlacement.isTooLongForTheSystemMenu(900, screen: .infinity))
    }
}
