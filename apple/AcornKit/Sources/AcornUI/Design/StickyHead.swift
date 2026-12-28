import SwiftUI

extension View {
    func staysOnTop(travel: CGFloat) -> some View { modifier(StaysOnTop(travel: travel)) }
}

private struct StaysOnTop: ViewModifier {
    var travel: CGFloat

    func body(content: Content) -> some View {
        let travel = travel
        content
            .frame(maxWidth: .infinity)
            // Only while it lies over rows; before, it is part of the page.
            // In here the place counts after the move: at the top it is 0.
            .background {
                AcornColor.raised.background(AcornColor.raised)
                    .overlay(alignment: .bottom) { Divider() }
                    .visualEffect { c, g in c.opacity(g.frame(in: .scrollView(axis: .vertical)).minY < 0.5 ? 1 : 0) }
            }
            .visualEffect { c, g in c.offset(y: Self.offset(g, travel)) }
            .zIndex(1)
    }

    nonisolated private static func offset(_ g: GeometryProxy, _ travel: CGFloat) -> CGFloat {
        min(max(0, -g.frame(in: .scrollView(axis: .vertical)).minY), max(0, travel))
    }
}
