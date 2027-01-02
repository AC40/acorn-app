#if os(iOS)
import AcornKit
import SwiftUI

struct NewWordsFade: ViewModifier {
    private static let time = 0.3
    var letters: Int?
    @State private var reach = 0.0
    @State private var fullyShown: Int?

    func body(content: Content) -> some View {
        Group {
            if let letters, letters != fullyShown {
                content.textRenderer(NewWordsRenderer(edge: NewWordsEdge(letters: letters, reach: reach)))
            } else {
                content
            }
        }
        .onChange(of: letters, initial: true) { old, new in
            guard let new else { return }
            guard let old, old <= new else { return showFully(new) }
            withAnimation(.linear(duration: Self.time)) { reach = NewWordsEdge.reach(over: new) }
        }
        .task(id: letters) {
            guard let letters, letters != fullyShown else { return }
            try? await Task.sleep(for: .seconds(Self.time + 0.05))
            if !Task.isCancelled { showFully(letters) }
        }
    }

    private func showFully(_ letters: Int) {
        reach = NewWordsEdge.reach(over: letters)
        fullyShown = letters
    }
}

private struct NewWordsRenderer: TextRenderer {
    var edge: NewWordsEdge
    var animatableData: Double {
        get { edge.reach }
        set { edge.reach = newValue }
    }

    func draw(layout: Text.Layout, in context: inout GraphicsContext) {
        guard !edge.isPast, let first = layout.first?.places.min(), let last = layout.last?.places.max() else {
            for line in layout { context.draw(line) }
            return
        }
        let places = first.distance(to: last) + 1
        func opacity(at place: Text.Layout.CharacterIndex?) -> Double {
            place.map { edge.opacity(at: first.distance(to: $0), of: places) } ?? 1
        }
        let firstSoftLine = layout.lastIndex { opacity(at: $0.places.min()) == 1 } ?? layout.startIndex
        for line in layout[..<firstSoftLine] { context.draw(line) }
        for run in layout[firstSoftLine...].joined() {
            if opacity(at: run.characterIndices.max()) == 1 {
                context.draw(run)
                continue
            }
            for glyph in run {
                var soft = context
                soft.opacity = opacity(at: glyph.characterIndices.min())
                soft.draw(glyph)
            }
        }
    }
}

private extension Text.Layout.Line {
    var places: [Text.Layout.CharacterIndex] { flatMap(\.characterIndices) }
}
#endif
