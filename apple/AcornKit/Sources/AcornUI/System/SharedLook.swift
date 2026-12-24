import AcornBlob
import AcornKit
import SwiftUI

extension AcornTheme {
    /// Extensions have settings of their own: they take the app's theme from the shared folder.
    public static func useShared(_ space: SharedSpace = .current) {
        current = space.settings.theme.flatMap(AcornTheme.init(rawValue:)) ?? .acorn
    }

    #if os(macOS)
    /// The app's text size, for the share sheet. It says how large the sheet
    /// is then. (Widgets have a fixed size, so their text keeps its own.)
    public static func useSharedTextSize(_ space: SharedSpace = .current) -> CGSize {
        TextScale.current = CGFloat(TextScale.valid(space.settings.textScale)) / 100
        return shareSheetSize
    }

    static var shareSheetSize: CGSize { CGSize(width: max(400, textScaled(420)), height: min(680, max(500, textScaled(520)))) }
    #endif
}

extension View {
    /// The light or dark side chosen in the app, in an extension.
    public func sharedAppearance(_ space: SharedSpace = .current) -> some View {
        preferredColorScheme(AppearanceMode.shared(space))
    }
}

extension AppearanceMode {
    /// The side chosen in the app. Nil: as the system.
    static func shared(_ space: SharedSpace) -> ColorScheme? { space.settings.appearance.flatMap(AppearanceMode.init(rawValue:))?.colorScheme }
    public static var shared: ColorScheme? { shared(.current) }
}

#if canImport(UIKit)
extension Color {
    /// One side of a colour of the theme, whatever surrounds it.
    public func fixed(_ side: ColorScheme) -> Color {
        Color(uiColor: UIColor(self).resolvedColor(with: UITraitCollection(userInterfaceStyle: side == .dark ? .dark : .light)))
    }
}
#endif
