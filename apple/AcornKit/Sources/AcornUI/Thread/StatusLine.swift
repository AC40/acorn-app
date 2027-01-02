import AcornKit
import SwiftUI

@MainActor
@Observable
final class StatusLine {
    enum Phase: Equatable { case gone, shown, emptyRoom }

    static let wait = Duration.milliseconds(750)
    static let shortestStay = Duration.milliseconds(500)
    static let roomStays = Duration.milliseconds(1500)

    private(set) var phase = Phase.gone
    @ObservationIgnored var height: CGFloat = 0
    @ObservationIgnored private var isWanted = false
    @ObservationIgnored private var shownAt = ContinuousClock.now
    @ObservationIgnored private var next: Task<Void, Never>?

    var takesRoom: Bool { phase != .gone }

    func want(_ wanted: Bool, atOnce: Bool, answerStarts: Bool) {
        guard wanted != isWanted || (wanted && atOnce && phase == .gone) else { return }
        isWanted = wanted
        if wanted {
            if phase == .shown { cancel() } else if atOnce { show() } else { after(Self.wait) { $0.show() } }
        } else if phase != .shown {
            if phase == .gone || answerStarts { go(to: .gone) } else { emptyRoom() }
        } else if answerStarts {
            go(to: .gone)
        } else {
            after(max(.zero, Self.shortestStay - shownAt.duration(to: .now))) { $0.emptyRoom() }
        }
    }

    func rowCameIn() {
        if phase == .emptyRoom, !isWanted { go(to: .gone) }
    }

    func leave() {
        isWanted = false
        go(to: .gone)
    }

    private func show() {
        cancel()
        shownAt = .now
        phase = .shown
    }

    private func emptyRoom() {
        go(to: .emptyRoom)
        after(Self.roomStays) { $0.go(to: .gone) }
    }

    private func go(to new: Phase) {
        cancel()
        if phase != new { phase = new }
    }

    private func cancel() {
        next?.cancel()
        next = nil
    }

    private func after(_ time: Duration, _ act: @escaping (StatusLine) -> Void) {
        cancel()
        next = Task { [weak self] in
            try? await Task.sleep(for: time)
            guard !Task.isCancelled, let self else { return }
            act(self)
        }
    }
}

struct StatusLineKeeper: ViewModifier {
    var line: StatusLine
    var scroller: ThreadScroller
    var thread: ThreadStore
    var isWanted: Bool

    func body(content: Content) -> some View {
        content
            .onChange(of: thread.items.last?.idKeptWhenSent) { line.rowCameIn() }
            .onChange(of: isWanted, initial: true) { _, wanted in
                line.want(wanted, atOnce: scroller.isOpening, answerStarts: thread.items.last?.status == .streaming)
            }
            .onChange(of: line.takesRoom) { _, comes in scroller.statusLineChanged(closes: !comes) }
    }
}
