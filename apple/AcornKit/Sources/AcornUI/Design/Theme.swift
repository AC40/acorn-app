import AcornBlob
import AcornTangram
import SwiftUI
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

extension Color {
    nonisolated init(light: Color, dark: Color) {
        self.init(dynamic: { isDark, _ in isDark ? dark : light })
    }

    nonisolated init(hex: String) {
        self = (TangramColor(hex: hex) ?? TangramColor(0.6, 0.6, 0.6)).color
    }

    nonisolated static func rgb(_ hex: UInt32) -> Color {
        Color(.sRGB, red: Double((hex >> 16) & 0xFF) / 255, green: Double((hex >> 8) & 0xFF) / 255, blue: Double(hex & 0xFF) / 255)
    }
}

nonisolated public enum AcornTheme: String, CaseIterable, Identifiable, Sendable {
    case acorn
    case quiet
    case glass

    public static let key = "theme"
    public var id: String { rawValue }

    var title: String {
        switch self {
        case .acorn: "Acorn"
        case .quiet: String(localized: "Quiet")
        case .glass: String(localized: "Glass")
        }
    }

    var note: String {
        switch self {
        case .acorn: String(localized: "Warm paper and caramel.")
        case .quiet: String(localized: "Plain grays, almost no color.")
        case .glass: String(localized: "Translucent panes with your system accent color.")
        }
    }

    nonisolated(unsafe) static var current: AcornTheme = stored

    static var stored: AcornTheme {
        AcornTheme(rawValue: UserDefaults.standard.string(forKey: key) ?? "") ?? .acorn
    }

    var displayDesign: Font.Design { self == .acorn ? .serif : .default }

    func sample(dark: Bool) -> (page: [Color], card: Color, ink: Color, accent: Color) {
        switch (self, dark) {
        case (.acorn, false): ([.rgb(0xFAF7F2)], .rgb(0xFFFFFF), .rgb(0x2B231C), .rgb(0xAA5E28))
        case (.acorn, true): ([.rgb(0x161412)], .rgb(0x221F1B), .rgb(0xF2ECE4), .rgb(0xE0965A))
        case (.quiet, false): ([.rgb(0xFBFBFA)], .rgb(0xFFFFFF), .rgb(0x1F1F1E), .rgb(0x3A3A38))
        case (.quiet, true): ([.rgb(0x151515)], .rgb(0x212121), .rgb(0xEDEDEC), .rgb(0xDEDEDB))
        case (.glass, false): ([.rgb(0xDCE6F7), .rgb(0xEDEEF2), .rgb(0xF4E1EC)], Color.white.opacity(0.62), .rgb(0x1C1E22), .systemAccent)
        case (.glass, true): ([.rgb(0x222B3D), .rgb(0x1B1D22), .rgb(0x33252F)], Color.white.opacity(0.09), .rgb(0xF1F3F6), .systemAccent)
        }
    }

    var isTranslucent: Bool {
        #if os(macOS)
        self == .glass
        #else
        false
        #endif
    }
}

nonisolated struct Tone: Sendable {
    var light: Color
    var dark: Color
    init(_ light: Color, _ dark: Color) { self.light = light; self.dark = dark }
    init(_ light: UInt32, _ dark: UInt32) { self.init(.rgb(light), .rgb(dark)) }
}

extension Color {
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

    nonisolated static var systemAccent: Color {
        #if canImport(UIKit)
        Color(uiColor: .systemBlue)
        #else
        Color(nsColor: .controlAccentColor)
        #endif
    }
}

nonisolated public enum AcornColor {
    private static let black = Color.rgb(0x000000)
    private static let white = Color.rgb(0xFFFFFF)

    #if os(macOS)
    private static let glassCanvas = Tone(Color.rgb(0xF4F6F9).opacity(0.88), Color.rgb(0x17191D).opacity(0.88))
    private static let glassPane = Tone(white.opacity(0.26), white.opacity(0.04))
    private static let glassSurface = Tone(white.opacity(0.62), white.opacity(0.075))
    #else
    private static let glassCanvas = Tone(0xF2F3F7, 0x0E0F12)
    private static let glassPane = Tone(0xEBEDF2, 0x16181C)
    private static let glassSurface = Tone(0xFFFFFF, 0x1D2025)
    #endif

    public static let canvas = Color(acorn: Tone(0xFAF7F2, 0x161412), quiet: Tone(0xFBFBFA, 0x151515), glass: glassCanvas,
        glassContrast: Tone(0xF4F6F9, 0x17191D))
    #if os(iOS)
    static let page = Color(acorn: Tone(0xF4EFE7, 0x161412), quiet: Tone(0xF3F3F1, 0x121212), glass: glassCanvas,
        glassContrast: Tone(0xF4F6F9, 0x17191D))
    #else
    static let page = canvas
    #endif
    static let pane = Color(acorn: Tone(0xF3EEE6, 0x1D1A17), quiet: Tone(0xF4F4F2, 0x1B1B1B), glass: glassPane,
        glassContrast: Tone(0xE9ECF1, 0x1E2126))
    #if os(macOS)
    static let paneLift = Color(acorn: Tone(white.opacity(0.15), white.opacity(0.07)), quiet: Tone(white.opacity(0.15), white.opacity(0.07)),
                                       glass: Tone(white.opacity(0.15), white.opacity(0.07)))
    #endif
    static let surface = Color(acorn: Tone(0xFFFFFF, 0x221F1B), quiet: Tone(0xFFFFFF, 0x212121), glass: glassSurface,
        glassContrast: Tone(0xFFFFFF, 0x24272C))
    static let request = Color(acorn: Tone(0xFFFFFF, 0x221F1B), quiet: Tone(0xFFFFFF, 0x212121), glass: Tone(0xFFFFFF, 0x24272C))
    static let raised = Color(acorn: Tone(0xFFFDFA, 0x2A2622), quiet: Tone(0xFFFFFF, 0x282828),
                                     glass: Tone(Color.rgb(0xFBFCFD).opacity(0.94), Color.rgb(0x2A2D33).opacity(0.94)),
        glassContrast: Tone(0xFFFFFF, 0x2A2D33))
    static let floatingTint = Color(acorn: Tone(Color.rgb(0xFFFDFA).opacity(0.72), Color.rgb(0x2A2622).opacity(0.72)),
                                    quiet: Tone(Color.rgb(0xFFFFFF).opacity(0.72), Color.rgb(0x282828).opacity(0.72)),
                                    glass: Tone(Color.rgb(0xFBFCFD).opacity(0.66), Color.rgb(0x2A2D33).opacity(0.66)),
        contrast: Tone(0xFFFFFF, 0x2A2826))
    static let sunken = Color(acorn: Tone(0xF1ECE4, 0x131110), quiet: Tone(0xF1F1EF, 0x101010),
                                     glass: Tone(black.opacity(0.05), black.opacity(0.26)))
    static let control = Color(acorn: Tone(Color.rgb(0x2A1F14).opacity(0.055), Color.rgb(0xFFF4E6).opacity(0.085)),
                                      quiet: Tone(black.opacity(0.05), white.opacity(0.08)),
                                      glass: Tone(black.opacity(0.05), white.opacity(0.10)))
    static let hairline = Color(acorn: Tone(Color.rgb(0x2A1F14).opacity(0.10), Color.rgb(0xFFF4E6).opacity(0.10)),
                                       quiet: Tone(black.opacity(0.09), white.opacity(0.09)),
                                       glass: Tone(black.opacity(0.09), white.opacity(0.13)),
        contrast: Tone(black.opacity(0.42), white.opacity(0.45)))
    static let hairlineStrong = Color(acorn: Tone(Color.rgb(0x2A1F14).opacity(0.18), Color.rgb(0xFFF4E6).opacity(0.18)),
                                             quiet: Tone(black.opacity(0.16), white.opacity(0.17)),
                                             glass: Tone(black.opacity(0.17), white.opacity(0.22)),
        contrast: Tone(black.opacity(0.62), white.opacity(0.65)))

    public static let ink = Color(acorn: Tone(0x2B231C, 0xF2ECE4), quiet: Tone(0x1F1F1E, 0xEDEDEC), glass: Tone(0x1C1E22, 0xF1F3F6),
        contrast: Tone(0x000000, 0xFFFFFF))
    static let inkSecondary = Color(acorn: Tone(0x71655A, 0xADA195), quiet: Tone(0x6B6B68, 0xA3A3A0), glass: Tone(0x5A606B, 0xABB1BC),
        contrast: Tone(0x3D3833, 0xD9D4CE))
    static let inkTertiary = Color(acorn: Tone(0x92887C, 0x7A6F64), quiet: Tone(0x8D8D89, 0x737370), glass: Tone(0x828792, 0x7A808C),
        contrast: Tone(0x524C46, 0xC2BCB5))

    public static let accent = Color(acorn: Tone(0xAA5E28, 0xE0965A), quiet: Tone(0x3A3A38, 0xDEDEDB),
                                     glass: Tone(.systemAccent, .systemAccent), acornContrast: Tone(0x84420F, 0xF3B98A))
    static let accentSoft = Color(acorn: Tone(Color.rgb(0xAA5E28).opacity(0.12), Color.rgb(0xE0965A).opacity(0.16)),
                                         quiet: Tone(black.opacity(0.06), white.opacity(0.09)),
                                         glass: Tone(Color.systemAccent.opacity(0.14), Color.systemAccent.opacity(0.22)),
        contrast: Tone(black.opacity(0.13), white.opacity(0.2)))
    static let onAccent = Color(acorn: Tone(.white, .rgb(0x1E1813)), quiet: Tone(.white, .rgb(0x1A1A1A)), glass: Tone(.white, .white))

    static let onTint = Color(acorn: Tone(0xFFFFFF, 0x1E1813), quiet: Tone(0xFFFFFF, 0x1A1A1A), glass: Tone(0xFFFFFF, 0x17191D))

    static let onInk = Color(acorn: Tone(0xFFFFFF, 0x1E1813), quiet: Tone(0xFFFFFF, 0x1A1A1A), glass: Tone(0xFFFFFF, 0x17191D))

    public static let moss = Color(acorn: Tone(0x4E7D3C, 0x86B86F), quiet: Tone(0x577D5E, 0x8FB596), glass: Tone(0x217E37, 0x30D158),
        contrast: Tone(0x2C5A1E, 0xA9DD92))
    static let amber = Color(acorn: Tone(0xB67D12, 0xE8B24A), quiet: Tone(0xA68336, 0xD6B56E), glass: Tone(0xB86E00, 0xFFC53D),
        contrast: Tone(0x734A00, 0xFFD482))
    static let rust = Color(acorn: Tone(0xB8432B, 0xEE7A5E), quiet: Tone(0xAD5843, 0xDE8B76), glass: Tone(0xD12B1F, 0xFF6961),
        contrast: Tone(0x972912, 0xFFA48D))
    static let sky = Color(acorn: Tone(0x3D75A4, 0x7DB3E0), quiet: Tone(0x507899, 0x8FB4D4), glass: Tone(0x0A70C3, 0x5AB8FF),
        contrast: Tone(0x1B4F7B, 0xA8D4F8))
    static let plum = Color(acorn: Tone(0x7D4F8F, 0xC193D3), quiet: Tone(0x7E6190, 0xBBA0CB), glass: Tone(0x8944AB, 0xDA8FFF),
        contrast: Tone(0x5B316C, 0xDFBCEC))

    static let userBubble = Color(acorn: Tone(0xF2E4D4, 0x3A2C20), quiet: Tone(0xEFEFEC, 0x2B2B2B),
                                         glass: Tone(black.opacity(0.06), white.opacity(0.085)))

    public static let blobPalettes: [[String]] = [
        ["#F6A66B", "#E0603F", "#FFD38A"],
        ["#8BC98A", "#3F8F6B", "#D8EFA0"],
        ["#8FB8F2", "#5168D8", "#C7A6FF"],
        ["#F7A8C8", "#C2549B", "#FFD0A8"],
        ["#F4D06F", "#E39B2D", "#FFF1B8"],
        ["#86D7D0", "#2F8E9E", "#C6F0B8"],
        ["#C9A27A", "#7A4E2D", "#F0D9B5"],
        ["#B9A6F5", "#6C4FC4", "#F5B8E1"],
        ["#A9B4C2", "#4D5B70", "#DDE6EF"],
        ["#F4838A", "#C93A52", "#FFC2BC"],
        ["#B07CC6", "#6F3A8E", "#E6C3EE"],
        ["#7CC4EE", "#2F82C4", "#CDEBFA"],
        ["#8FDDB8", "#2F9E7C", "#D9F6E0"],
        ["#C3D95A", "#7E9C2B", "#F0F3A8"],
        ["#DCCBB2", "#A98F70", "#F5ECDD"],
        ["#77777F", "#3D3D46", "#C4C4CB"],
    ]
}

nonisolated enum Space {
    static let xs: CGFloat = 4
    static let s: CGFloat = 8
    static let m: CGFloat = 12
    static let l: CGFloat = 16
    static let xl: CGFloat = 24
    static let xxl: CGFloat = 32
}

nonisolated enum Radius {
    static let xs: CGFloat = 4
    static let s: CGFloat = 7
    static let m: CGFloat = 10
    static let l: CGFloat = 14
    #if os(iOS)
    static let card: CGFloat = 22
    #else
    static let card: CGFloat = l
    #endif
    static let panel: CGFloat = 18
    static let xl: CGFloat = 20

    static func inside(_ outer: CGFloat, inset: CGFloat) -> CGFloat { max(outer - inset, xs) }
}

#if os(macOS)
nonisolated enum MacPoints {
    static let message: CGFloat = 14
    static let body: CGFloat = 13.5
    static let callout: CGFloat = 12.5
    static let caption: CGFloat = 11.5
    static let micro: CGFloat = 10.5
}
#endif

extension Font {
    static func acornDisplay(_ size: CGFloat, weight: Font.Weight = .semibold) -> Font {
        .system(size: size, weight: weight, design: AcornTheme.current.displayDesign)
    }

    #if os(macOS)
    static var acornTitle: Font { .system(size: 20, weight: .semibold) }
    static var acornHeadline: Font { .system(size: 13, weight: .semibold) }
    static var acornBody: Font { .system(size: MacPoints.body) }
    static var acornMessage: Font { .system(size: MacPoints.message) }
    static var acornCallout: Font { .system(size: MacPoints.callout) }
    public static var acornCaption: Font { .system(size: MacPoints.caption) }
    static var acornMicro: Font { .system(size: MacPoints.micro, weight: .medium) }
    static var acornPartHeader: Font { .system(size: 11, weight: .semibold) }
    static var acornMono: Font { .system(size: 12, design: .monospaced) }
    #else
    static let acornTitle = Font.system(.title2, weight: .semibold)
    static let acornHeadline = Font.system(.headline)
    static let acornBody = Font.system(.body)
    static let acornMessage = Font.system(.body)
    static let acornCallout = Font.system(.callout)
    public static let acornCaption = Font.system(.caption)
    static let acornMicro = Font.system(.caption2, weight: .medium)
    static let acornMono = Font.system(.footnote, design: .monospaced)
    #endif
}

extension View {
    func acornCard(padding: CGFloat = Space.m, radius: CGFloat = Radius.l, fill: Color = AcornColor.surface) -> some View {
        self.padding(padding)
            .acornSurface(fill, radius: radius)
    }

    func acornSectionLabel() -> some View {
        #if os(iOS)
        self.font(.system(.subheadline, weight: .semibold)).foregroundStyle(AcornColor.inkSecondary)
        #else
        self.font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).textCase(.uppercase).tracking(0.6)
        #endif
    }
}

extension View {
    @ViewBuilder func acornSettingsLabel() -> some View {
        #if os(iOS)
        acornSectionLabel()
        #else
        font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink)
        #endif
    }
}

extension View {
    func acornThemed(window: Bool = false) -> some View { modifier(ThemedRoot(window: window)) }

    @ViewBuilder
    func acornWindowBackground() -> some View {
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
            content.id(look).modifier(ThemedPage()).acornWindowBackground()
        } else {
            content.id(look).modifier(ThemedPage())
        }
    }
}

struct ThemedPage: ViewModifier {
    func body(content: Content) -> some View {
        #if os(macOS)
        if TextScale.current > 1.25 {
            content.font(.system(size: 13)).controlSize(.large).tint(AcornColor.accent)
        } else {
            content.font(.system(size: 13)).tint(AcornColor.accent)
        }
        #else
        content.tint(AcornColor.accent)
        #endif
    }
}
