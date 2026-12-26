import AcornKit
import Foundation
import SwiftUI
import Testing
@testable import AcornUI

@MainActor @Suite("The banner over a lost connection")
struct ConnectionBannerTests {
    private let gone = AcornError(code: "network", message: "The server is not reachable.")

    @Test func itStaysWhileTheAppTriesAgain() {
        let next = Date(timeIntervalSince1970: 1_800_000_000)
        #expect(ConnectionBanner.message(.waiting(retryAt: next, failures: 1, error: gone)) == nil)
        #expect(ConnectionBanner.message(.connecting(failures: 1, error: gone)) == nil)
        let waiting = ConnectionBanner.message(.waiting(retryAt: next, failures: 2, error: gone))
        let trying = ConnectionBanner.message(.connecting(failures: 2, error: gone))
        #expect(waiting?.detail == .next(next) && trying?.detail == .trying)
        #expect(waiting?.title == gone.message && trying?.title == gone.message)
        #expect(ConnectionBanner.message(.connected) == nil && ConnectionBanner.message(.idle) == nil)
        #expect(ConnectionBanner.message(.unauthorized) != nil)
    }

    /// Said once when it goes and once when it is back, not at each try.
    @Test func voiceOverHearsBothEnds() {
        let waiting = StreamState.waiting(retryAt: .now, failures: 2, error: gone), trying = StreamState.connecting(failures: 2, error: gone)
        let first = StreamState.connecting(failures: 1, error: gone)
        #expect(ConnectionBanner.announcement(from: first, to: waiting)?.isUrgent == true)
        #expect(ConnectionBanner.announcement(from: waiting, to: trying) == nil && ConnectionBanner.announcement(from: trying, to: waiting) == nil)
        #expect(ConnectionBanner.announcement(from: trying, to: .connected)?.text == "Connected again")
        #expect(ConnectionBanner.announcement(from: .unauthorized, to: .connected)?.text == "Connected again")
        #expect(ConnectionBanner.announcement(from: first, to: .connected) == nil)
        #expect(ConnectionBanner.announcement(from: trying, to: .unauthorized)?.isUrgent == true)
    }
}

@MainActor @Suite("Pies")
struct PieChartTests {
    @Test func theSmallestPartsGoTogether() {
        let parts = (1...8).map { PieChart.Part(name: "\($0)", value: Double($0)) } + [PieChart.Part(name: "None", value: 0)]
        let slices = PieChart.slices(parts)
        #expect(slices.map(\.name) == ["8", "7", "6", "5", "4", "Others"] && slices.last?.value == 6)
        #expect(slices.dropLast().map(\.tint) == Array(PieChart.hues.prefix(5)))
        #expect(PieChart.slices(Array(parts.prefix(6))).count == 6)
    }

    @Test func colorsOfTheirOwnAreKeptOnlyWhenAllDiffer() {
        let two = [PieChart.Part(name: "a", value: 2, tint: .red), PieChart.Part(name: "b", value: 1, tint: .green)]
        #expect(PieChart.slices(two).map(\.tint) == [.red, .green])
        let same = two.map { PieChart.Part(name: $0.name, value: $0.value, tint: .red) }
        #expect(PieChart.slices(same).map(\.tint) == Array(PieChart.hues.prefix(2)))
        // The gray of "Others" counts as well: a page draws a choice without a color in it.
        let tints: [Color] = [.red, .green, .blue, .orange, AcornColor.inkTertiary, .pink, .purple]
        let many = tints.enumerated().map { PieChart.Part(name: "\($0)", value: Double(9 - $0), tint: $1) }
        #expect(PieChart.slices(many).dropLast().map(\.tint) == Array(PieChart.hues.prefix(5)))
        #expect(PieChart.slices(many.filter { $0.tint != AcornColor.inkTertiary } + [PieChart.Part(name: "last", value: 1, tint: .brown)]).first?.tint == .red)
    }
}

#if os(macOS)
@MainActor @Suite("Children on lines")
struct FlowLayoutTests {
    private func size(_ widths: [CGFloat], in width: CGFloat) -> CGSize {
        let view = FlowLayout(spacing: 10) { ForEach(widths.indices, id: \.self) { Color.clear.frame(width: widths[$0], height: 20) } }
        return NSHostingController(rootView: view).sizeThatFits(in: CGSize(width: width, height: 1000))
    }

    @Test func aChildGoesToTheNextLineWhenItDoesNotFit() {
        #expect(size([40, 40], in: 90) == CGSize(width: 90, height: 20))
        #expect(size([40, 40], in: 89) == CGSize(width: 40, height: 50))
        #expect(size([40, 40, 80], in: 100) == CGSize(width: 90, height: 50))
    }
}
#endif
