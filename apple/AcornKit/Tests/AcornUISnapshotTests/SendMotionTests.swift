import CoreGraphics
import Foundation
import QuartzCore
import Testing
@testable import AcornKit
@testable import AcornUI

private nonisolated final class CountingLayer: CALayer {
    private(set) var slides = 0
    override func add(_ anim: CAAnimation, forKey key: String?) { slides += 1 }
}

@MainActor
struct SendMotionTests {
    private let room = SlideToNextPlace.Room(size: CGSize(width: 700, height: 600), top: 50, bottom: 120)

    @Test func aGrowingAnswerSlidesOnlyAtTheEndOfAThreadWhoseRoomStays() {
        #expect(SlideToNextPlace.slides(.growth(in: room), in: room, fromEnd: 0.4))
        #expect(!SlideToNextPlace.slides(.growth(in: room), in: room, fromEnd: 60))
        var smaller = room
        smaller.bottom += 40
        #expect(!SlideToNextPlace.slides(.growth(in: room), in: smaller, fromEnd: 0))
    }

    @Test func aReportThatNothingMovedDoesNotStopTheSlideOfTheNextLine() {
        let content = CountingLayer()
        var slides = SlideToNextPlace()
        slides.armForGrowth(at: 100, in: room)
        slides.moved(to: 100, fromEnd: 23, in: room, content: content, down: 1)
        #expect(content.slides == 0)
        slides.moved(to: 123, fromEnd: 0, in: room, content: content, down: 1)
        #expect(content.slides == (Motion.reduced ? 0 : 1))
    }

    @Test func aNewRowSlidesAlsoWhenTheMessageFieldShrinks() {
        var larger = room
        larger.bottom -= 100
        #expect(SlideToNextPlace.slides(.newRow, in: larger, fromEnd: 60))
    }

    @Test func onlyAnAnswerThatStartsTakesThePlaceOfTheDots() {
        func row(_ kind: ItemKind, _ status: ItemStatus) -> ThreadRow {
            .item(Item(id: "i", threadId: "t", seq: 1, kind: kind, author: Author(type: .bot), createdAt: Date(timeIntervalSince1970: 0), status: status, text: "The", data: nil), showsAvatar: true)
        }
        #expect(row(.assistantMessage, .streaming).takesThePlaceOfTheDots)
        #expect(!row(.assistantMessage, .done).takesThePlaceOfTheDots)
        #expect(!row(.turnSummary, .done).takesThePlaceOfTheDots)
    }
}

@Suite("Send motion in the source", .readsTheSource)
struct SendMotionSourceTests {
    @Test func theLookOfAMessageNeverAsksWhetherTheServerHasIt() throws {
        let asks = #"isMessageText, item\.isMessage\)|\.opacity\(item\.isLocal|contains\(where: \\\.isMessage\)|isAfterPause = item\.isMessage |hasLineBelow: Bool \{ (takesActions|item\.isMessage) "#
        for (name, text) in try SourceFiles.swift() where name.hasPrefix("Thread/") {
            for (n, line) in text.components(separatedBy: "\n").enumerated() where line.range(of: asks, options: .regularExpression) != nil {
                Issue.record("\(name):\(n + 1) use isSentOrUnsentMessage: a message must not change its look when the server confirms it")
            }
        }
    }
}
