import SwiftUI

extension View {
    @ViewBuilder
    func acornFloating(in shape: some InsettableShape, tint: Color? = nil, interactive: Bool = false) -> some View {
        #if os(macOS)
        background {
            shape.fill(.ultraThinMaterial.shadow(.drop(color: .black.opacity(0.14), radius: 10, y: 4)))
            shape.fill(tint ?? AcornColor.floatingTint)
        }
        .overlay(shape.strokeBorder(AcornColor.hairlineStrong).allowsHitTesting(false))
        #else
        modifier(FloatingGlass(shape: shape, tint: tint, interactive: interactive))
        #endif
    }

    func acornFloating(radius: CGFloat = Radius.l) -> some View {
        acornFloating(in: RoundedRectangle(cornerRadius: radius, style: .continuous))
    }

    func acornSurface(_ fill: Color = AcornColor.surface, radius: CGFloat = Radius.card, stroke: Color = AcornColor.hairline,
                             lineWidth: CGFloat = 1, dash: [CGFloat] = []) -> some View {
        background(fill, in: RoundedRectangle(cornerRadius: radius, style: .continuous))
            .acornOutline(radius: radius, stroke: stroke, lineWidth: lineWidth, dash: dash)
    }

    func acornRequest() -> some View {
        padding(12).acornSurface(AcornColor.request, stroke: AcornColor.hairlineStrong)
    }

    func acornWell(radius: CGFloat = Radius.m, stroke: Color = .clear) -> some View {
        acornSurface(AcornColor.control, radius: radius, stroke: stroke)
    }

    func acornClipped(radius: CGFloat = Radius.card, stroke: Color = AcornColor.hairline) -> some View {
        clipShape(RoundedRectangle(cornerRadius: radius, style: .continuous)).acornOutline(radius: radius, stroke: stroke)
    }

    func acornOutline(radius: CGFloat = Radius.card, stroke: Color = AcornColor.hairline, lineWidth: CGFloat = 1, dash: [CGFloat] = []) -> some View {
        overlay(RoundedRectangle(cornerRadius: radius, style: .continuous)
            .strokeBorder(stroke, style: StrokeStyle(lineWidth: lineWidth, dash: dash)).allowsHitTesting(false))
    }

    func acornPill(_ fill: Color = AcornColor.surface, stroke: Color = AcornColor.hairline) -> some View {
        background(fill, in: Capsule())
            .overlay(Capsule().strokeBorder(stroke).allowsHitTesting(false))
    }
}

public struct SolidPage: View {
    public init() {}
    public var body: some View {
        ZStack {
            if AcornTheme.current.isTranslucent { Color(light: .rgb(0xF4F6F9), dark: .rgb(0x17191D)) }
            AcornColor.canvas
        }
    }
}

struct ActionBar<Content: View>: View {
    static var height: CGFloat { textScaled(30) }
    @ViewBuilder var content: Content

    var body: some View {
        HStack(spacing: 1) { content }
            .padding(.horizontal, 3)
            .frame(height: Self.height)
            .acornFloating(in: Capsule())
            .fixedSize()
    }
}

struct ActionBarDivider: View {
    var body: some View {
        Rectangle().fill(AcornColor.hairlineStrong).frame(width: 1, height: 14).padding(.horizontal, 3)
    }
}

#if os(macOS)
extension View {
    func acornSidePane() -> some View { modifier(SidePane()) }
}

private struct SidePane: ViewModifier {
    static let inset: CGFloat = 8
    static let radius: CGFloat = 18
    private var shape: RoundedRectangle { RoundedRectangle(cornerRadius: Self.radius, style: .continuous) }

    func body(content: Content) -> some View {
        content
            .safeAreaPadding([.horizontal, .bottom], Self.inset)
            .mask { shape.padding(Self.inset).ignoresSafeArea() }
            .background {
                shape.fill(AcornColor.paneLift).glassEffect(.regular, in: shape)
                    .padding(Self.inset).ignoresSafeArea()
            }
            .background { AcornColor.canvas.ignoresSafeArea() }
    }
}
#endif

#if os(iOS)
extension View {
    @ViewBuilder func acornLiftGround(_ shows: Bool = true) -> some View {
        let shape = RoundedRectangle(cornerRadius: Radius.l, style: .continuous).inset(by: -8)
        if shows { background(AcornColor.canvas, in: shape).contentShape(.contextMenuPreview, shape) } else { self }
    }
}

/// Floating things that stand together, as one piece of glass. The glass tells
/// what is in it whether it is light or dark itself. A message field with more
/// than one line stayed light when the system turned dark (one line did not),
/// with the buttons beside it and the keyboard. So the app's own scheme is
/// taken from outside the glass.
struct FloatingGroup<Content: View>: View {
    var spacing: CGFloat
    @ViewBuilder var content: Content
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        GlassEffectContainer(spacing: spacing) { content.environment(\.colorScheme, scheme) }
    }
}

/// Glass over a picture or a dark block turns dark by itself, in a light
/// theme too, and flips the colours of what is on it: the message field was
/// grey with white, or black, text. So the content keeps the app's own scheme
/// and gets the theme's floating colour under it.
private struct FloatingGlass<S: InsettableShape>: ViewModifier {
    var shape: S
    var tint: Color?
    var interactive: Bool
    @Environment(\.colorScheme) private var scheme

    func body(content: Content) -> some View {
        content
            .background { if tint == nil { shape.fill(AcornColor.floatingTint).allowsHitTesting(false) } }
            .environment(\.colorScheme, scheme)
            .glassEffect(.regular.tint(tint).interactive(interactive), in: shape)
    }
}
#endif
