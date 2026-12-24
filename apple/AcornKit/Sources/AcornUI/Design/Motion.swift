import SwiftUI
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

/// How things move in Acorn. Use these instead of `.snappy`, `.default` or a
/// bare `withAnimation { }`, so that every part of the app moves the same way.
///
/// Rules (see the review of 2026-12-18):
/// - No bounce in the UI. Bounce is only for the blob and the onboarding.
/// - Nothing grows from nothing: never `.scale` alone (that is scale 0).
///   Use `.pop`, which starts at 85 %.
/// - Never `.move(edge:)` for content inside a layout. It moves a view by
///   its whole height, over its neighbours. Use `.reveal` for content that
///   opens in place, and a short `.offset` for things that float.
/// - Things opened with a key (command palette, `/` menu, notes for a key
///   press) appear at once. An animation on an action done a hundred times a
///   day makes it feel slow.
/// - Closing is faster than opening.
/// - Under Reduce Motion each of them is a short fade, and nothing moves.
enum Motion {
    /// Content that opens in place (thinking, tool details, a summary). The
    /// rows below move down with the same curve as the content is uncovered.
    @MainActor static var expand: Animation { reduced ? fade : Animation.spring(duration: 0.3, bounce: 0) }
    /// The same content closing.
    @MainActor static var collapse: Animation { reduced ? fade : Animation.spring(duration: 0.22, bounce: 0) }
    /// Small changes on screen: a button that swaps, a status text, a
    /// selection bar, a slider knob.
    @MainActor static var quick: Animation { reduced ? fade : Animation.spring(duration: 0.2, bounce: 0) }
    /// A message, a banner or a card that is added to or taken from a list.
    @MainActor static var standard: Animation { reduced ? fade : Animation.spring(duration: 0.26, bounce: 0) }
    /// Something that floats in over the content (a toast). A strong
    /// ease-out: fast at the start, a soft stop.
    @MainActor static var enter: Animation { reduced ? fade : Animation.timingCurve(0.23, 1, 0.32, 1, duration: 0.28) }
    /// The same thing going away.
    @MainActor static var exit: Animation { reduced ? fade : Animation.timingCurve(0.23, 1, 0.32, 1, duration: 0.18) }
    /// A whole page that replaces another (onboarding steps).
    @MainActor static var page: Animation { reduced ? fade : Animation.spring(duration: 0.38, bounce: 0) }
    /// Opacity only. Used under Reduce Motion instead of movement.
    nonisolated static let fade = Animation.easeOut(duration: 0.16)

    /// True when the person turned on Reduce Motion.
    @MainActor static var reduced: Bool {
        #if canImport(UIKit)
        UIAccessibility.isReduceMotionEnabled
        #else
        NSWorkspace.shared.accessibilityDisplayShouldReduceMotion
        #endif
    }

    /// Opens or closes content in place: `expand` when opening, `collapse`
    /// when closing, a short fade under Reduce Motion.
    @MainActor static func toggle(opening: Bool, _ change: () -> Void) {
        withAnimation(reduced ? fade : (opening ? expand : collapse), change)
    }

    /// `animation`, or a short fade under Reduce Motion.
    @MainActor static func gentle(_ animation: Animation) -> Animation {
        reduced ? fade : animation
    }
}

// MARK: - Transitions

/// Content that opens in place. It is uncovered from its top edge at the
/// pace at which the space for it grows, so it never draws over the row
/// above it or the rows below it that are still moving down. It fades in a
/// little faster than it is uncovered, and out before it is covered.
///
/// `nonisolated`: SwiftUI also works out transitions on its render thread. A
/// closure bound to the main actor, which is the default in this module, ends
/// the app there.
nonisolated struct RevealTransition: Transition {
    /// Reduce Motion: only the fade.
    var still = false
    nonisolated func body(content: Content, phase: TransitionPhase) -> some View {
        content
            .mask(alignment: .top) {
                // Wider than the content, or it cuts the shadow of a bar.
                Rectangle().padding(-24).scaleEffect(x: 1, y: phase.isIdentity || still ? 1 : 0.0001, anchor: .top)
            }
            .animation(Motion.fade) { $0.opacity(phase.isIdentity ? 1 : 0) }
    }
}

extension Transition where Self == RevealTransition {
    /// See `RevealTransition`.
    @MainActor static var reveal: RevealTransition { RevealTransition(still: Motion.reduced) }
}

extension AnyTransition {
    /// See `RevealTransition`.
    @MainActor static var reveal: AnyTransition { AnyTransition(RevealTransition(still: Motion.reduced)) }

    /// A small control that swaps with another in the same place (send and
    /// stop): from 85 %, never from nothing.
    @MainActor static var pop: AnyTransition { Motion.reduced ? .opacity : .opacity.combined(with: .scale(scale: 0.85)) }

    /// One thing takes the place of another with other words in it: the old one
    /// goes at once and the new one fades in, so two texts never lie on each other.
    @MainActor static var swap: AnyTransition { .asymmetric(insertion: .opacity.animation(Motion.fade), removal: .identity) }

    /// A toast at the top: comes down 8 points, goes up and out faster.
    @MainActor static var toastFromTop: AnyTransition {
        Motion.reduced ? .opacity : .asymmetric(insertion: .opacity.combined(with: .offset(y: -8)).animation(Motion.enter),
                    removal: .opacity.combined(with: .offset(y: -4)).animation(Motion.exit))
    }

    /// Content that floats in from below (an error over the controls).
    @MainActor static var riseFromBelow: AnyTransition {
        Motion.reduced ? .opacity : .asymmetric(insertion: .opacity.combined(with: .offset(y: 10)).animation(Motion.enter),
                    removal: .opacity.animation(Motion.exit))
    }
}
