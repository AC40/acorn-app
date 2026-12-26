import SwiftUI

/// Padding for full-page library screens. On iOS the navigation bar shows the
/// large title, so pages skip their own display title and sit closer to it.
public enum PageMetrics {
    #if os(iOS)
    /// From the edge of a group to the words of its rows, as in the system's lists.
    public static let rowInset: CGFloat = 16
    static let rowHeight: CGFloat = 52
    /// The title and the small print of a group stand over the words of its rows.
    static let labelInset: CGFloat = 16
    static let footerInk = AcornColor.inkSecondary
    static let horizontal: CGFloat = 16
    static let vertical: CGFloat = 8
    static let showsDisplayTitle = false
    /// Where a page stands in a wide window: on the iPad under its title,
    /// which the system puts at the leading edge.
    static let side: HorizontalAlignment = .leading
    #else
    public static let rowInset: CGFloat = Space.m
    /// Not 0: with that a row outside a scrolling page may shrink to nothing.
    static let rowHeight: CGFloat? = nil
    static let labelInset: CGFloat = Space.xs
    static let footerInk = AcornColor.inkTertiary
    static let horizontal: CGFloat = 24
    static let vertical: CGFloat = 24
    static let showsDisplayTitle = true
    static let side: HorizontalAlignment = .center
    #endif
    /// Between the header and the parts of a page.
    static let spacing: CGFloat = 20
}
