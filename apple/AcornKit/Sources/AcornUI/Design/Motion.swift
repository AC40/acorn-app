import SwiftUI
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

enum Motion {
    @MainActor static var expand: Animation { reduced ? fade : Animation.spring(duration: 0.3, bounce: 0) }
    @MainActor static var collapse: Animation { reduced ? fade : Animation.spring(duration: 0.22, bounce: 0) }
    @MainActor static var quick: Animation { reduced ? fade : Animation.spring(duration: 0.2, bounce: 0) }
    @MainActor static var standard: Animation { reduced ? fade : Animation.spring(duration: 0.26, bounce: 0) }
    @MainActor static var enter: Animation { reduced ? fade : Animation.timingCurve(0.23, 1, 0.32, 1, duration: 0.28) }
    @MainActor static var exit: Animation { reduced ? fade : Animation.timingCurve(0.23, 1, 0.32, 1, duration: 0.18) }
    @MainActor static var page: Animation { reduced ? fade : Animation.spring(duration: 0.38, bounce: 0) }
    @MainActor static var close: Animation { reduced ? fade : Animation.spring(duration: closeTime, bounce: 0) }
    nonisolated static let slideTime = 0.3
    nonisolated static let closeTime = 0.24
    nonisolated static let fade = Animation.easeOut(duration: 0.16)

    @MainActor static var reduced: Bool {
        #if canImport(UIKit)
        UIAccessibility.isReduceMotionEnabled
        #else
        NSWorkspace.shared.accessibilityDisplayShouldReduceMotion
        #endif
    }

    @MainActor static func toggle(opening: Bool, _ change: () -> Void) {
        withAnimation(opening ? expand : collapse, change)
    }
}

/// Content that opens in place. It is uncovered from its top edge at the
/// pace at which the space for it grows, so it never draws over the row
/// above it or the rows below it that are still moving down. It fades in a
/// little faster than it is uncovered, and out before it is covered.
///
/// `nonisolated`: SwiftUI also works out transitions on its render thread. A
/// closure bound to the main actor, which is the default in this module, ends
/// the app there.
nonisolated struct RevealTransition: Transition {
    var still = false
    nonisolated func body(content: Content, phase: TransitionPhase) -> some View {
        content
            .mask(alignment: .top) {
                Rectangle().padding(-24).scaleEffect(x: 1, y: phase.isIdentity || still ? 1 : 0.0001, anchor: .top)
            }
            .animation(Motion.fade) { $0.opacity(phase.isIdentity ? 1 : 0) }
    }
}

extension ContentTransition {
    static var symbolSwap: ContentTransition { .symbolEffect(.replace, options: .speed(1.6)) }
}

extension Transition where Self == RevealTransition {
    @MainActor static var reveal: RevealTransition { RevealTransition(still: Motion.reduced) }
}

extension AnyTransition {
    @MainActor static var reveal: AnyTransition { AnyTransition(RevealTransition(still: Motion.reduced)) }

    @MainActor static var pop: AnyTransition { Motion.reduced ? .opacity : .opacity.combined(with: .scale(scale: 0.85)) }

    @MainActor static var swap: AnyTransition { .asymmetric(insertion: .opacity.animation(Motion.fade), removal: .identity) }

    static var thereAtOnce: AnyTransition { .asymmetric(insertion: .identity, removal: .opacity) }

    @MainActor static var afterTheSlide: AnyTransition {
        .asymmetric(insertion: .opacity.animation(Motion.fade.delay(Motion.reduced ? 0 : Motion.slideTime / 3)), removal: .opacity)
    }

    @MainActor static var leavesQuickly: AnyTransition { .asymmetric(insertion: .opacity, removal: .opacity.animation(Motion.fade)) }

    @MainActor static var toastFromTop: AnyTransition {
        Motion.reduced ? .opacity : .asymmetric(insertion: .opacity.combined(with: .offset(y: -8)).animation(Motion.enter),
                    removal: .opacity.combined(with: .offset(y: -4)).animation(Motion.exit))
    }

    @MainActor static var floatInFromTrailing: AnyTransition {
        Motion.reduced ? .opacity : .asymmetric(insertion: .opacity.combined(with: .offset(x: 14)).animation(Motion.enter),
                    removal: .opacity.combined(with: .offset(x: 8)).animation(Motion.exit))
    }

    @MainActor static var floatInFromLeading: AnyTransition {
        Motion.reduced ? .opacity : .asymmetric(insertion: .opacity.combined(with: .offset(x: -14)).animation(Motion.enter),
                    removal: .opacity.combined(with: .offset(x: -8)).animation(Motion.exit))
    }

    @MainActor static func riseFromMessageField(startsBehindIt: Bool) -> AnyTransition {
        guard !Motion.reduced else { return .opacity }
        let rise = AnyTransition.offset(y: 36).animation(Motion.expand)
        return .asymmetric(insertion: startsBehindIt ? rise : .opacity.animation(Motion.fade).combined(with: rise), removal: .opacity)
    }

    @MainActor static var riseFromBelow: AnyTransition {
        Motion.reduced ? .opacity : .asymmetric(insertion: .opacity.combined(with: .offset(y: 10)).animation(Motion.enter),
                    removal: .opacity.animation(Motion.exit))
    }
}
