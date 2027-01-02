import SwiftUI

struct EdgeBlur: View {
    enum Edge { case top, bottom }

    var edge: Edge
    @Environment(\.accessibilityReduceTransparency) private var reducesTransparency
    @Environment(\.colorSchemeContrast) private var contrast
    @Environment(\.standsInSidePane) private var standsInPane

    nonisolated static let reachPastBar: CGFloat = 12

    nonisolated static func veil(blurs: Bool) -> [(opacity: Double, location: Double)] {
        blurs ? [(0.9, 0), (0.7, 0.55), (0, 1)] : [(1, 0), (0.9, 0.6), (0, 1)]
    }

    private var blurs: Bool { !reducesTransparency && contrast == .standard && !standsInPane }

    var body: some View {
        ZStack {
            if blurs {
                Rectangle().fill(.ultraThinMaterial)
                    .mask { LinearGradient(stops: [.init(color: .black, location: 0.35), .init(color: .clear, location: 1)], startPoint: .top, endPoint: .bottom) }
            }
            CanvasFade(stops: Self.veil(blurs: blurs).map { .init(color: AcornColor.canvas.opacity($0.opacity), location: $0.location) })
        }
        .scaleEffect(y: edge == .top ? 1 : -1)
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}

extension View {
    func blursBehindField() -> some View {
        background {
            EdgeBlur(edge: .bottom)
                .padding(.top, -EdgeBlur.reachPastBar)
                .ignoresSafeArea(edges: .bottom)
        }
    }

    func blursUnderToolbar(height: CGFloat) -> some View {
        overlay(alignment: .top) {
            if height > 0 {
                EdgeBlur(edge: .top)
                    .frame(height: height + EdgeBlur.reachPastBar)
                    .offset(y: -height)
            }
        }
    }
}
