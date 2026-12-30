import AcornKit
import Foundation
import Testing
@testable import AcornUI

@MainActor
@Suite("What the toast says beside each state of the connection")
struct ErrorBesideBannerTests {
    nonisolated private static let away = AcornError.network(URLError(.cannotConnectToHost))
    nonisolated private static let signedOut = AcornError(code: "unauthorized", message: "This device isn't signed in.", status: 401)
    nonisolated private static let refused = AcornError(code: "no_shape", message: "The brain drew nothing that looks right.", status: 502)
    private let withBanner: [StreamState] = [.waiting(retryAt: .now, failures: 2, error: away), .connecting(failures: 2, error: away), .unauthorized]
    private let withoutBanner: [StreamState] = [.idle, .connecting(failures: 1, error: away), .waiting(retryAt: .now, failures: 1, error: away), .connected]

    @Test(arguments: [away, signedOut]) func aLoadStaysUnsaidInEveryStateWithABanner(_ error: AcornError) {
        for state in withBanner { #expect(ErrorBesideBanner(error, isLostLoad: true, state).isSaidByBanner, "\(state)") }
        for state in withoutBanner {
            let shown = ErrorBesideBanner(error, isLostLoad: true, state)
            #expect(!shown.isSaidByBanner && shown.error == error, "\(state)")
        }
    }

    @Test(arguments: [away, signedOut]) func anActionKeepsItsWordsWhenTheConnectionIsBack(_ error: AcornError) {
        let live = ErrorBesideBanner(.unfinished, isLostLoad: false, .connected)
        #expect(live.error == .unfinished && !live.isSaidByBanner)
        for state in withBanner { #expect(ErrorBesideBanner(error, isLostLoad: false, state) == live, "\(state)") }
    }

    @Test func anotherErrorKeepsItsOwnWords() {
        for state in withBanner + withoutBanner {
            let shown = ErrorBesideBanner(Self.refused, isLostLoad: false, state)
            #expect(shown.error == Self.refused && !shown.isSaidByBanner, "\(state)")
        }
    }
}
