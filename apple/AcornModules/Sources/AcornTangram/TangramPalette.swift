import SwiftUI

extension TangramColor {
    /// The colors of a bot that has none of its own.
    public static let standard = [TangramColor(124 / 255, 92 / 255, 1), TangramColor(1, 111 / 255, 181 / 255), TangramColor(1, 179 / 255, 71 / 255)]

    public var color: Color { Color(.sRGB, red: r, green: g, blue: b) }
}
