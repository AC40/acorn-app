import SwiftUI

struct CanvasFade: View {
    var stops: [Gradient.Stop]
    @Environment(\.standsInSidePane) private var standsInPane

    var body: some View {
        let fade = LinearGradient(stops: stops, startPoint: .top, endPoint: .bottom)
        if standsInPane { Color.clear } else if AcornTheme.current.isTranslucent { fade.overlay(fade) } else { fade }
    }
}

#if os(macOS)
struct ToolbarBackButton: View {
    var label: String
    var action: () -> Void

    var body: some View {
        Button(action: action) { Label(label, systemImage: "chevron.left").clickableWhereItsBarButtonLightsUp() }.help(label).accessibilityLabel(label)
    }
}

private struct ClickableWhereItsBarButtonLightsUp: ViewModifier {
    private let fartherThanTheBarPadsItsButtons: CGFloat = 24

    func body(content: Content) -> some View {
        content
            .padding(fartherThanTheBarPadsItsButtons)
            .contentShape(Rectangle())
            .padding(-fartherThanTheBarPadsItsButtons)
    }
}

extension View {
    func clickableWhereItsBarButtonLightsUp() -> some View { modifier(ClickableWhereItsBarButtonLightsUp()) }
}

struct ToolbarTitle<Icon: View, Detail: View>: View {
    var title: String
    @ViewBuilder var icon: Icon
    @ViewBuilder var detail: Detail

    var body: some View {
        HStack(spacing: 8) {
            icon
            VStack(alignment: .leading, spacing: 1) {
                Text(title).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1)
                detail.font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
            }
        }
        .padding(.horizontal, 10)
        .frame(maxWidth: 360)
        .accessibilityElement(children: .combine)
    }
}

extension View {
    func noToolbarBand(fades: Bool) -> some View { modifier(NoToolbarBand(fades: fades)) }
}

private struct NoToolbarBand: ViewModifier {
    var fades: Bool
    @State private var toolbarHeight: CGFloat = 0

    func body(content: Content) -> some View {
        content
            .scrollEdgeEffectHidden(true, for: .top)
            .onGeometryChange(for: CGFloat.self) { $0.safeAreaInsets.top } action: { toolbarHeight = $0 }
            .overlay(alignment: .top) {
                if fades, toolbarHeight > 0 {
                    CanvasFade(stops: [.init(color: AcornColor.canvas, location: 0),
                                       .init(color: AcornColor.canvas, location: 0.75),
                                       .init(color: AcornColor.canvas.opacity(0), location: 1)])
                        .frame(height: toolbarHeight)
                        .offset(y: -toolbarHeight)
                        .allowsHitTesting(false)
                }
            }
            .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
    }
}

/// No band and no line under the toolbar: the page itself fades out before it
/// reaches the arrows and the title. A mask, not a layer of the window's color
/// over the page: that one is seen as a rectangle in a see-through theme.
struct FadesUnderToolbar: ViewModifier {
    func body(content: Content) -> some View {
        content
            .scrollEdgeEffectHidden(true, for: .top)
            .mask {
                GeometryReader { g in
                    let bar = g.safeAreaInsets.top
                    VStack(spacing: 0) {
                        Color.clear.frame(height: bar * 0.7)
                        LinearGradient(colors: [.clear, .black], startPoint: .top, endPoint: .bottom).frame(height: bar * 0.3 + 8)
                        Color.black
                    }
                    .ignoresSafeArea()
                }
            }
            .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
    }
}
#endif
