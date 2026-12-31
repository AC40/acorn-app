#if os(macOS)
import AppKit
import SwiftUI
import Testing

@MainActor
@Suite("Pictures wait until the app is at rest", .serialized)
struct SteadyTests {
    private final class Late: NSTextField {
        var high: CGFloat = 19
        override var intrinsicContentSize: NSSize { NSSize(width: 100, height: high) }
    }

    private struct Field: NSViewRepresentable {
        let view: Late
        func makeNSView(context: Context) -> Late { view }
        func updateNSView(_ view: Late, context: Context) {}
    }

    private final class Work {
        var left = 20
        var isAnswered = false

        func next() {
            guard left > 0 else { return }
            left -= 1
            DispatchQueue.main.async { self.next() }
        }
    }

    @Test func anOpenRequestIsNoRest() async throws {
        let traffic = Steady.Traffic(), work = Work()
        traffic.begin()
        let answer = Task {
            await Snapshot.spin(0.3)
            work.isAnswered = true
            traffic.end()
        }
        try await Steady.rest(traffic)
        #expect(work.isAnswered)
        await answer.value
    }

    @Test func workThatWaitsForTheMainThreadIsNoRest() async throws {
        let work = Work()
        work.next()
        try await Steady.rest(Steady.Traffic())
        #expect(work.left == 0)
    }

    @Test func aFieldWithAnOldHeightIsMeasuredAgain() async throws {
        let field = Late()
        let window = Steady.window(Field(view: field).fixedSize(), size: CGSize(width: 200, height: 60), dark: false)
        try await Steady.rest(Steady.Traffic())
        #expect(field.frame.height == 19)
        field.high = 17
        Steady.measureFieldsAgain(in: window)
        try await Steady.rest(Steady.Traffic())
        #expect(field.frame.height == 17)
        window.contentView = nil
    }
}
#endif
