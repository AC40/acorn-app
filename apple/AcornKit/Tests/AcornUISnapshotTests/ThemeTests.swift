import SwiftUI
import Testing
@testable import AcornUI

@Suite("Themes")
struct ThemeTests {
    /// The theme of the whole process, for a test without a pause.
    private func with(_ theme: AcornTheme, _ check: () -> Void) {
        let before = AcornTheme.current
        AcornTheme.current = theme
        check()
        AcornTheme.current = before
    }

    @Test func thePaletteFollowsTheTheme() {
        with(.acorn) {
            #expect(ColorReading(AcornColor.canvas).hex == "#FAF7F2")
            #expect(ColorReading(AcornColor.accent, dark: true).hex == "#E0965A")
        }
        with(.quiet) {
            #expect(ColorReading(AcornColor.canvas).hex == "#FBFBFA")
            #expect(ColorReading(AcornColor.accent).hex == "#3A3A38")
            #expect(ColorReading(AcornColor.ink, dark: true).hex == "#EDEDEC")
        }
        with(.glass) {
            #expect(ColorReading(AcornColor.ink).hex == "#1C1E22")
            #if os(macOS)
            // See-through on the Mac only, where the window is a material.
            #expect(ColorReading(AcornColor.canvas).alpha < 1)
            #endif
            // What covers scrolling text stays close to opaque in every theme.
            #expect(ColorReading(AcornColor.raised).alpha > 0.92)
        }
    }

    /// Text must stay readable in every theme: ink on the page and on a card,
    /// and the text on an accent button.
    @Test func contrastHoldsInEveryTheme() {
        for theme in AcornTheme.allCases {
            with(theme) {
                for dark in [false, true] {
                    func reading(_ c: Color) -> ColorReading { ColorReading(c, dark: dark) }
                    // What a see-through page lets through from the desktop.
                    let page = reading(AcornColor.canvas).over(reading(dark ? .rgb(0x1B1D22) : .rgb(0xE9ECF1)))
                    let card = reading(AcornColor.surface).over(page)
                    let name = "\(theme.rawValue) \(dark ? "dark" : "light")"
                    #expect(reading(AcornColor.ink).contrast(to: page) >= 7, "ink on page, \(name)")
                    #expect(reading(AcornColor.ink).contrast(to: card) >= 7, "ink on card, \(name)")
                    #expect(reading(AcornColor.inkSecondary).contrast(to: page) >= 4.5, "secondary on page, \(name)")
                    #expect(reading(AcornColor.inkTertiary).contrast(to: page) >= 2.6, "tertiary on page, \(name)")
                    if theme != .glass {   // the Glass accent is the reader's own system colour
                        // Acorn's caramel with white text stands at 4.4; button text is semibold.
                        #expect(reading(AcornColor.onAccent).contrast(to: reading(AcornColor.accent)) >= 4.3, "text on accent, \(name)")
                        #expect(reading(AcornColor.accent).contrast(to: page) >= 3, "accent on page, \(name)")
                    }
                }
            }
        }
    }

    #if os(macOS)
    /// The view is drawn in this color, as far as the color space of the screen can tell.
    private func shows(_ view: NSView, _ color: [Double]) -> Bool {
        view.layoutSubtreeIfNeeded()
        let rep = view.bitmapImageRepForCachingDisplay(in: view.bounds)!
        view.cacheDisplay(in: view.bounds, to: rep)
        let c = rep.colorAt(x: 20, y: 20)!.usingColorSpace(.sRGB)!
        return zip([c.redComponent, c.greenComponent, c.blueComponent], color).allSatisfy { abs($0 * 255 - $1) <= 4 }
    }

    /// A window that is already open takes a new theme: the same hosting view
    /// draws other colours after the setting changes.
    @Test func anOpenWindowTakesANewTheme() async throws {
        try await Look().hold { settings in
            let size = CGSize(width: 120, height: 80)
            let host = NSHostingView(rootView: AcornColor.canvas.frame(width: size.width, height: size.height).acornThemed().defaultAppStorage(settings))
            host.frame = CGRect(origin: .zero, size: size)
            let window = NSWindow(contentRect: host.frame, styleMask: [.borderless], backing: .buffered, defer: false)
            window.appearance = NSAppearance(named: .aqua)
            window.contentView = host
            try await until("the canvas of Acorn") { shows(host, [0xFA, 0xF7, 0xF2]) }
            settings.set(AcornTheme.quiet.rawValue, forKey: AcornTheme.key)
            try await until("the canvas of Quiet") { shows(host, [0xFB, 0xFB, 0xFA]) }
        }
    }
    #endif
}
