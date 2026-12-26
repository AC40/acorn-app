import SwiftUI

/// Wraps children onto new lines, from the left or from the right edge.
struct FlowLayout: Layout {
    var spacing: CGFloat = 6
    var alignment = HorizontalAlignment.leading

    private struct Line { var items: [(view: LayoutSubview, size: CGSize)] = []; var width: CGFloat = 0; var height: CGFloat = 0 }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let most = proposal.width ?? .infinity
        let lines = lines(subviews, width: most)
        return CGSize(width: min(lines.map(\.width).max() ?? 0, most), height: lines.reduce(0) { $0 + $1.height } + spacing * CGFloat(max(0, lines.count - 1)))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for line in lines(subviews, width: bounds.width) {
            var x = alignment == .trailing ? bounds.maxX - line.width : bounds.minX
            for (view, size) in line.items {
                view.place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(size))
                x += size.width + spacing
            }
            y += line.height + spacing
        }
    }

    private func lines(_ subviews: Subviews, width: CGFloat) -> [Line] {
        var lines: [Line] = []
        for view in subviews {
            var size = view.sizeThatFits(.unspecified)
            // A child wider than the whole line wraps inside it instead of
            // running over the edge.
            if size.width > width { size = view.sizeThatFits(ProposedViewSize(width: width, height: nil)) }
            if lines.isEmpty || lines[lines.count - 1].width + spacing + size.width > width { lines.append(Line()) }
            var line = lines.removeLast()
            line.width += (line.items.isEmpty ? 0 : spacing) + size.width
            line.height = max(line.height, size.height)
            line.items.append((view, size))
            lines.append(line)
        }
        return lines
    }
}
