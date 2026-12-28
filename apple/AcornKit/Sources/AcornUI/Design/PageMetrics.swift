import SwiftUI

public enum PageMetrics {
    #if os(iOS)
    public static let rowInset: CGFloat = 16
    static let rowHeight: CGFloat = 52
    static let labelInset: CGFloat = 16
    static let footerInk = AcornColor.inkSecondary
    static let horizontal: CGFloat = 16
    static let vertical: CGFloat = 8
    static let showsDisplayTitle = false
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
    static let spacing: CGFloat = 20
}
