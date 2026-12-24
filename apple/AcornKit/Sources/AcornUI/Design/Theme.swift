import AcornBlob
import SwiftUI
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

// MARK: - Colors

extension Color {
    /// A color with separate light and dark values.
    nonisolated public init(light: Color, dark: Color) {
        #if canImport(UIKit)
        self.init(uiColor: UIColor { $0.userInterfaceStyle == .dark ? UIColor(dark) : UIColor(light) })
        #else
        self.init(nsColor: NSColor(name: nil) { appearance in
            appearance.bestMatch(from: [.darkAqua, .vibrantDark, .accessibilityHighContrastDarkAqua]) != nil ? NSColor(dark) : NSColor(light)
        })
        #endif
    }

    /// `#RRGGBB` or `RRGGBB`; falls back to gray.
    nonisolated public init(hex: String) {
        let s = hex.trimmingCharacters(in: CharacterSet(charactersIn: "# ")).lowercased()
        var v: UInt64 = 0
        guard s.count == 6, Scanner(string: s).scanHexInt64(&v) else {
            self = Color(.sRGB, red: 0.6, green: 0.6, blue: 0.6)
            return
        }
        self = Color(.sRGB, red: Double((v >> 16) & 0xFF) / 255, green: Double((v >> 8) & 0xFF) / 255, blue: Double(v & 0xFF) / 255)
    }

    nonisolated static func rgb(_ hex: UInt32) -> Color {
        Color(.sRGB, red: Double((hex >> 16) & 0xFF) / 255, green: Double((hex >> 8) & 0xFF) / 255, blue: Double(hex & 0xFF) / 255)
    }
}

// MARK: - Themes

/// The look of the app. Each theme has a light and a dark side; the reader
/// chooses the side under Appearance.
nonisolated public enum AcornTheme: String, CaseIterable, Identifiable, Sendable {
    /// Warm paper, caramel accent, serif titles.
    case acorn
    /// Neutral greys, a graphite accent, very little colour.
    case quiet
    /// Cool greys, the system accent colour, panes that let the desktop through.
    case glass

    public static let key = "theme"
    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .acorn: "Acorn"
        case .quiet: "Quiet"
        case .glass: "Glass"
        }
    }

    public var note: String {
        switch self {
        case .acorn: "Warm paper and caramel."
        case .quiet: "Plain grays, almost no color."
        case .glass: "See-through panes and your system accent color."
        }
    }

    /// The theme the palette draws with. The colours read it each time they
    /// are resolved, so a view only has to be rebuilt to take a new theme
    /// (`acornThemed()` does that).
    nonisolated(unsafe) public static var current: AcornTheme = stored

    public static var stored: AcornTheme {
        AcornTheme(rawValue: UserDefaults.standard.string(forKey: key) ?? "") ?? .acorn
    }

    /// Titles are set in a serif face in the Acorn theme only.
    public var displayDesign: Font.Design { self == .acorn ? .serif : .default }

    /// Fixed colours for a picture of the theme (the theme picker), whatever
    /// the current theme is. `page` is a gradient from the first to the last.
    func sample(dark: Bool) -> (page: [Color], card: Color, ink: Color, accent: Color) {
        switch (self, dark) {
        case (.acorn, false): ([.rgb(0xFAF7F2)], .rgb(0xFFFFFF), .rgb(0x2B231C), .rgb(0xB4642A))
        case (.acorn, true): ([.rgb(0x161412)], .rgb(0x221F1B), .rgb(0xF2ECE4), .rgb(0xE0965A))
        case (.quiet, false): ([.rgb(0xFBFBFA)], .rgb(0xFFFFFF), .rgb(0x1F1F1E), .rgb(0x3A3A38))
        case (.quiet, true): ([.rgb(0x151515)], .rgb(0x212121), .rgb(0xEDEDEC), .rgb(0xDEDEDB))
        case (.glass, false): ([.rgb(0xDCE6F7), .rgb(0xEDEEF2), .rgb(0xF4E1EC)], Color.white.opacity(0.62), .rgb(0x1C1E22), .systemAccent)
        case (.glass, true): ([.rgb(0x222B3D), .rgb(0x1B1D22), .rgb(0x33252F)], Color.white.opacity(0.09), .rgb(0xF1F3F6), .systemAccent)
        }
    }

    /// True when panes are see-through and need a window that is, too.
    public var isTranslucent: Bool {
        #if os(macOS)
        self == .glass
        #else
        false
        #endif
    }
}

/// A light and a dark value.
nonisolated struct Tone: Sendable {
    var light: Color
    var dark: Color
    init(_ light: Color, _ dark: Color) { self.light = light; self.dark = dark }
    init(_ light: UInt32, _ dark: UInt32) { self.init(.rgb(light), .rgb(dark)) }
}

extension Color {
    /// A colour that follows the theme and the light or dark side.
    /// - contrast: what it is with Increase Contrast, in every theme;
    ///   `glassContrast` and `acornContrast` in that theme only.
    nonisolated init(acorn: Tone, quiet: Tone, glass: Tone, contrast: Tone? = nil, glassContrast: Tone? = nil, acornContrast: Tone? = nil) {
        self.init(dynamic: { dark, strong in
            if strong, let tone = (AcornTheme.current == .glass ? glassContrast : AcornTheme.current == .acorn ? acornContrast : nil) ?? contrast { return dark ? tone.dark : tone.light }
            let tone: Tone
            switch AcornTheme.current {
            case .acorn: tone = acorn
            case .quiet: tone = quiet
            case .glass: tone = glass
            }
            return dark ? tone.dark : tone.light
        })
    }

    nonisolated init(dynamic pick: @escaping @Sendable (_ dark: Bool, _ strong: Bool) -> Color) {
        #if canImport(UIKit)
        self.init(uiColor: UIColor { UIColor(pick($0.userInterfaceStyle == .dark, AcornContrast.forced ?? ($0.accessibilityContrast == .high))) })
        #else
        self.init(nsColor: NSColor(name: nil) { appearance in
            NSColor(pick(appearance.bestMatch(from: [.darkAqua, .vibrantDark, .accessibilityHighContrastDarkAqua]) != nil,
                         AcornContrast.forced ?? appearance.name.rawValue.contains("HighContrast")))
        })
        #endif
    }

    /// The accent colour the reader chose for the whole system.
    nonisolated static var systemAccent: Color {
        #if canImport(UIKit)
        Color(uiColor: .systemBlue)
        #else
        Color(nsColor: .controlAccentColor)
        #endif
    }
}

/// The palette. Every colour follows the theme (`AcornTheme.current`).
nonisolated public enum AcornColor {
    private static let black = Color.rgb(0x000000)
    private static let white = Color.rgb(0xFFFFFF)

    #if os(macOS)
    // The Glass window is a material; pages lay a veil over it. Thick
    // enough that the text of a window behind never reads through a page:
    // the desktop's colour still comes through, its shapes do not.
    private static let glassCanvas = Tone(Color.rgb(0xF4F6F9).opacity(0.88), Color.rgb(0x17191D).opacity(0.88))
    private static let glassPane = Tone(white.opacity(0.26), white.opacity(0.04))
    private static let glassSurface = Tone(white.opacity(0.62), white.opacity(0.075))
    #else
    private static let glassCanvas = Tone(0xF2F3F7, 0x0E0F12)
    private static let glassPane = Tone(0xEBEDF2, 0x16181C)
    private static let glassSurface = Tone(0xFFFFFF, 0x1D2025)
    #endif

    /// Window / screen background.
    public static let canvas = Color(acorn: Tone(0xFAF7F2, 0x161412), quiet: Tone(0xFBFBFA, 0x151515), glass: glassCanvas,
        glassContrast: Tone(0xF4F6F9, 0x17191D))
    /// Sidebar and secondary panes.
    public static let pane = Color(acorn: Tone(0xF3EEE6, 0x1D1A17), quiet: Tone(0xF4F4F2, 0x1B1B1B), glass: glassPane,
        glassContrast: Tone(0xE9ECF1, 0x1E2126))
    #if os(macOS)
    /// What the system's sidebar adds over its glass (measured against it):
    /// the details pane at the right takes the same.
    public static let paneLift = Color(acorn: Tone(white.opacity(0.15), white.opacity(0.07)), quiet: Tone(white.opacity(0.15), white.opacity(0.07)),
                                       glass: Tone(white.opacity(0.15), white.opacity(0.07)))
    #endif
    /// Cards on the canvas.
    public static let surface = Color(acorn: Tone(0xFFFFFF, 0x221F1B), quiet: Tone(0xFFFFFF, 0x212121), glass: glassSurface,
        glassContrast: Tone(0xFFFFFF, 0x24272C))
    /// Raised: popovers, composer, chips. Opaque enough in every theme to
    /// cover text that scrolls under it.
    public static let raised = Color(acorn: Tone(0xFFFDFA, 0x2A2622), quiet: Tone(0xFFFFFF, 0x282828),
                                     glass: Tone(Color.rgb(0xFBFCFD).opacity(0.94), Color.rgb(0x2A2D33).opacity(0.94)),
        glassContrast: Tone(0xFFFFFF, 0x2A2D33))
    /// Over the blur of floating things on the Mac (`acornFloating`): the
    /// raised colour, thin enough that the blur shows, thick enough to read on.
    static let floatingTint = Color(acorn: Tone(Color.rgb(0xFFFDFA).opacity(0.72), Color.rgb(0x2A2622).opacity(0.72)),
                                    quiet: Tone(Color.rgb(0xFFFFFF).opacity(0.72), Color.rgb(0x282828).opacity(0.72)),
                                    glass: Tone(Color.rgb(0xFBFCFD).opacity(0.66), Color.rgb(0x2A2D33).opacity(0.66)),
        contrast: Tone(0xFFFFFF, 0x2A2826))
    /// Sunken: code blocks, input wells.
    public static let sunken = Color(acorn: Tone(0xF1ECE4, 0x131110), quiet: Tone(0xF1F1EF, 0x101010),
                                     glass: Tone(black.opacity(0.05), black.opacity(0.26)))
    /// A control that lies on a pane or a page: buttons, chips, key caps. It
    /// is a veil, so it stands out by the same step on every ground; `sunken`
    /// is nearly black in the dark and made controls look like holes.
    public static let control = Color(acorn: Tone(Color.rgb(0x2A1F14).opacity(0.055), Color.rgb(0xFFF4E6).opacity(0.085)),
                                      quiet: Tone(black.opacity(0.05), white.opacity(0.08)),
                                      glass: Tone(black.opacity(0.05), white.opacity(0.10)))
    public static let hairline = Color(acorn: Tone(Color.rgb(0x2A1F14).opacity(0.10), Color.rgb(0xFFF4E6).opacity(0.10)),
                                       quiet: Tone(black.opacity(0.09), white.opacity(0.09)),
                                       glass: Tone(black.opacity(0.09), white.opacity(0.13)),
        contrast: Tone(black.opacity(0.42), white.opacity(0.45)))
    public static let hairlineStrong = Color(acorn: Tone(Color.rgb(0x2A1F14).opacity(0.18), Color.rgb(0xFFF4E6).opacity(0.18)),
                                             quiet: Tone(black.opacity(0.16), white.opacity(0.17)),
                                             glass: Tone(black.opacity(0.17), white.opacity(0.22)),
        contrast: Tone(black.opacity(0.62), white.opacity(0.65)))

    public static let ink = Color(acorn: Tone(0x2B231C, 0xF2ECE4), quiet: Tone(0x1F1F1E, 0xEDEDEC), glass: Tone(0x1C1E22, 0xF1F3F6),
        contrast: Tone(0x000000, 0xFFFFFF))
    public static let inkSecondary = Color(acorn: Tone(0x75695D, 0xADA195), quiet: Tone(0x6B6B68, 0xA3A3A0), glass: Tone(0x5A606B, 0xABB1BC),
        contrast: Tone(0x3D3833, 0xD9D4CE))
    public static let inkTertiary = Color(acorn: Tone(0xA4988B, 0x7A6F64), quiet: Tone(0x9C9C98, 0x737370), glass: Tone(0x858B96, 0x7A808C),
        contrast: Tone(0x524C46, 0xC2BCB5))

    /// Accent: toasted caramel in Acorn, graphite in Quiet, the system's in Glass.
    public static let accent = Color(acorn: Tone(0xB4642A, 0xE0965A), quiet: Tone(0x3A3A38, 0xDEDEDB),
                                     glass: Tone(.systemAccent, .systemAccent), acornContrast: Tone(0x84420F, 0xF3B98A))
    public static let accentSoft = Color(acorn: Tone(Color.rgb(0xB4642A).opacity(0.12), Color.rgb(0xE0965A).opacity(0.16)),
                                         quiet: Tone(black.opacity(0.06), white.opacity(0.09)),
                                         glass: Tone(Color.systemAccent.opacity(0.14), Color.systemAccent.opacity(0.22)),
        contrast: Tone(black.opacity(0.13), white.opacity(0.2)))
    public static let onAccent = Color(acorn: Tone(.white, .rgb(0x1E1813)), quiet: Tone(.white, .rgb(0x1A1A1A)), glass: Tone(.white, .white))

    /// Text and symbols on a fill in one of the colours below (a badge that
    /// waits for you, a button that destroys). These turn bright in the dark,
    /// where white on them could not be read.
    public static let onTint = Color(acorn: Tone(0xFFFFFF, 0x1E1813), quiet: Tone(0xFFFFFF, 0x1A1A1A), glass: Tone(0xFFFFFF, 0x17191D))

    /// Text and symbols on an ink-coloured fill (the Stop button).
    public static let onInk = Color(acorn: Tone(0xFFFFFF, 0x1E1813), quiet: Tone(0xFFFFFF, 0x1A1A1A), glass: Tone(0xFFFFFF, 0x17191D))

    public static let moss = Color(acorn: Tone(0x4F7F3D, 0x86B86F), quiet: Tone(0x5B8262, 0x8FB596), glass: Tone(0x248A3D, 0x30D158),
        contrast: Tone(0x2C5A1E, 0xA9DD92))
    public static let amber = Color(acorn: Tone(0xC98A14, 0xE8B24A), quiet: Tone(0xA88538, 0xD6B56E), glass: Tone(0xB86E00, 0xFFC53D),
        contrast: Tone(0x734A00, 0xFFD482))
    public static let rust = Color(acorn: Tone(0xB8432B, 0xEE7A5E), quiet: Tone(0xAD5843, 0xDE8B76), glass: Tone(0xD12B1F, 0xFF6961),
        contrast: Tone(0x972912, 0xFFA48D))
    public static let sky = Color(acorn: Tone(0x3F78A8, 0x7DB3E0), quiet: Tone(0x5580A3, 0x8FB4D4), glass: Tone(0x0A72C7, 0x5AB8FF),
        contrast: Tone(0x1B4F7B, 0xA8D4F8))
    public static let plum = Color(acorn: Tone(0x7D4F8F, 0xC193D3), quiet: Tone(0x7E6190, 0xBBA0CB), glass: Tone(0x8944AB, 0xDA8FFF),
        contrast: Tone(0x5B316C, 0xDFBCEC))

    /// User message bubble.
    public static let userBubble = Color(acorn: Tone(0xF2E4D4, 0x3A2C20), quiet: Tone(0xEFEFEC, 0x2B2B2B),
                                         // Grey, like Quiet: in Glass the accent is kept for what can be clicked.
                                         glass: Tone(black.opacity(0.06), white.opacity(0.085)))

    /// The color themes for bots: middle, dark, light. The seven tiles get seven shades of them.
    public static let blobPalettes: [[String]] = [
        ["#F6A66B", "#E0603F", "#FFD38A"], // ember
        ["#8BC98A", "#3F8F6B", "#D8EFA0"], // moss
        ["#8FB8F2", "#5168D8", "#C7A6FF"], // dusk
        ["#F7A8C8", "#C2549B", "#FFD0A8"], // blossom
        ["#F4D06F", "#E39B2D", "#FFF1B8"], // honey
        ["#86D7D0", "#2F8E9E", "#C6F0B8"], // lagoon
        ["#C9A27A", "#7A4E2D", "#F0D9B5"], // acorn
        ["#B9A6F5", "#6C4FC4", "#F5B8E1"], // lilac
        ["#A9B4C2", "#4D5B70", "#DDE6EF"], // slate
        ["#F4838A", "#C93A52", "#FFC2BC"], // cherry
        ["#B07CC6", "#6F3A8E", "#E6C3EE"], // grape
        ["#7CC4EE", "#2F82C4", "#CDEBFA"], // sky
        ["#8FDDB8", "#2F9E7C", "#D9F6E0"], // mint
        ["#C3D95A", "#7E9C2B", "#F0F3A8"], // lime
        ["#DCCBB2", "#A98F70", "#F5ECDD"], // sand
        ["#77777F", "#3D3D46", "#C4C4CB"], // ink
    ]
}

// MARK: - Spacing, radii

nonisolated public enum Space {
    public static let xxs: CGFloat = 2
    public static let xs: CGFloat = 4
    public static let s: CGFloat = 8
    public static let m: CGFloat = 12
    public static let l: CGFloat = 16
    public static let xl: CGFloat = 24
    public static let xxl: CGFloat = 32
    public static let xxxl: CGFloat = 48
}

nonisolated public enum Radius {
    public static let xs: CGFloat = 4
    public static let s: CGFloat = 7
    public static let m: CGFloat = 10
    public static let l: CGFloat = 14
    /// What floats over a chat: the message field, the task strip, a menu
    /// over the field, the command palette.
    public static let panel: CGFloat = 18
    public static let xl: CGFloat = 20

    /// The corner of a box inside another one, so that both curves keep the
    /// same distance (a highlighted row in a menu).
    public static func inside(_ outer: CGFloat, inset: CGFloat) -> CGFloat { max(outer - inset, xs) }
}

// MARK: - Type

extension Font {
    /// Display face for welcome screens, bot names on cards, empty states:
    /// a serif (New York) in the Acorn theme, the system face in the others.
    public static func acornDisplay(_ size: CGFloat, weight: Font.Weight = .semibold) -> Font {
        .system(size: size, weight: weight, design: AcornTheme.current.displayDesign)
    }

    #if os(macOS)
    // Computed: they follow the text size (`TextScale`).
    public static var acornTitle: Font { .system(size: 20, weight: .semibold) }
    public static var acornHeadline: Font { .system(size: 13, weight: .semibold) }
    public static var acornBody: Font { .system(size: 13.5) }
    public static var acornMessage: Font { .system(size: 14) }
    public static var acornCallout: Font { .system(size: 12.5) }
    public static var acornCaption: Font { .system(size: 11.5) }
    public static var acornMicro: Font { .system(size: 10.5, weight: .medium) }
    public static var acornMono: Font { .system(size: 12, design: .monospaced) }
    #else
    public static let acornTitle = Font.system(.title2, weight: .semibold)
    public static let acornHeadline = Font.system(.headline)
    public static let acornBody = Font.system(.body)
    public static let acornMessage = Font.system(.body)
    public static let acornCallout = Font.system(.callout)
    public static let acornCaption = Font.system(.caption)
    public static let acornMicro = Font.system(.caption2, weight: .medium)
    public static let acornMono = Font.system(.footnote, design: .monospaced)
    #endif
}

// MARK: - Common modifiers

extension View {
    /// A card: surface fill, hairline border, soft radius.
    public func acornCard(padding: CGFloat = Space.m, radius: CGFloat = Radius.l, fill: Color = AcornColor.surface) -> some View {
        self.padding(padding)
            .acornSurface(fill, radius: radius)
    }

    /// Small uppercase-ish section label style.
    public func acornSectionLabel() -> some View {
        self.font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).textCase(.uppercase).tracking(0.6)
    }

    @ViewBuilder
    public func `if`<T: View>(_ condition: Bool, transform: (Self) -> T) -> some View {
        if condition { transform(self) } else { self }
    }
}

// MARK: - Theme in a window

extension View {
    /// Follows the theme setting: the content is built again when the theme
    /// changes, because the palette is read when a view is drawn.
    /// With `window`, the window behind the content follows the theme too.
    public func acornThemed(window: Bool = false) -> some View { modifier(ThemedRoot(window: window)) }

    /// The window behind the content: the canvas colour, or a material that
    /// lets the desktop through in a see-through theme.
    @ViewBuilder
    public func acornWindowBackground() -> some View {
        #if os(macOS)
        if AcornTheme.current.isTranslucent {
            containerBackground(.regularMaterial, for: .window)
        } else {
            containerBackground(AcornColor.canvas, for: .window)
        }
        #else
        self
        #endif
    }
}

private struct ThemedRoot: ViewModifier {
    var window: Bool
    @AppStorage(AcornTheme.key) private var theme: AcornTheme = .acorn
    #if os(macOS)
    @AppStorage(TextScale.key) private var textScale = 100
    #endif

    private struct Look: Hashable { var theme: AcornTheme; var textScale: Int }

    /// Set before the content below is built, so that it reads the new
    /// palette and the new text size.
    private func apply() -> Look {
        AcornTheme.current = theme
        #if os(macOS)
        TextScale.current = CGFloat(TextScale.valid(textScale)) / 100
        return Look(theme: theme, textScale: TextScale.valid(textScale))
        #else
        return Look(theme: theme, textScale: 100)
        #endif
    }

    func body(content: Content) -> some View {
        let look = apply()
        if window {
            sized(content.id(look)).tint(AcornColor.accent).acornWindowBackground()
        } else {
            sized(content.id(look)).tint(AcornColor.accent)
        }
    }

    /// Text without a font of its own, and the system's controls.
    @ViewBuilder private func sized(_ content: some View) -> some View {
        #if os(macOS)
        if TextScale.current > 1.25 {
            content.font(.system(size: 13)).controlSize(.large)
        } else {
            content.font(.system(size: 13))
        }
        #else
        content
        #endif
    }
}

/// What a see-through window shows where no window is on screen: previews
/// and offscreen renders. A soft picture like a blurred desktop under glass.
struct GlassStandIn: View {
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        let dark = scheme == .dark
        ZStack {
            (dark ? Color.rgb(0x1B1D22) : Color.rgb(0xE9ECF1))
            LinearGradient(colors: [Color.rgb(0x5B8DEF).opacity(dark ? 0.20 : 0.16), .clear, Color.rgb(0xE58FB7).opacity(dark ? 0.14 : 0.13)],
                           startPoint: .topLeading, endPoint: .bottomTrailing)
            RadialGradient(colors: [Color.rgb(0x58C7B0).opacity(dark ? 0.14 : 0.14), .clear],
                           center: .init(x: 0.85, y: 0.1), startRadius: 0, endRadius: 520)
        }
    }
}

// MARK: - Haptics

/// Haptic feedback on iPhone; no-ops on Mac.
public enum Haptics {
    public static func tap() {
        #if os(iOS)
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        #endif
    }
    public static func soft() {
        #if os(iOS)
        UIImpactFeedbackGenerator(style: .soft).impactOccurred(intensity: 0.7)
        #endif
    }
    public static func success() {
        #if os(iOS)
        UINotificationFeedbackGenerator().notificationOccurred(.success)
        #endif
    }
    public static func warning() {
        #if os(iOS)
        UINotificationFeedbackGenerator().notificationOccurred(.warning)
        #endif
    }
    public static func error() {
        #if os(iOS)
        UINotificationFeedbackGenerator().notificationOccurred(.error)
        #endif
    }
    public static func selection() {
        #if os(iOS)
        UISelectionFeedbackGenerator().selectionChanged()
        #endif
    }
}

// MARK: - Keyboard

public enum Keyboard {
    /// Puts the on-screen keyboard away, whichever field has it (iPhone).
    @MainActor public static func dismiss() {
        #if os(iOS)
        UIApplication.shared.sendAction(#selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil)
        #endif
    }
}

// MARK: - Clipboard

public enum Clipboard {
    public static func copy(_ text: String) {
        #if os(iOS)
        UIPasteboard.general.string = text
        #else
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
        #endif
    }
    static func copy(_ picture: Drawing) {
        guard let png = picture.png else { return }
        #if os(iOS)
        UIPasteboard.general.setData(png, forPasteboardType: "public.png")
        #else
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setData(png, forType: .png)
        #endif
    }
}
