import AcornKit
import SwiftUI

struct StreamedText: View {
    var item: Item
    @State private var writer = Writer()
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?

    private var isStreaming: Bool { item.status == .streaming }

    var body: some View {
        let text = item.text ?? "", shown = writer.shown ?? (startsEmpty(text) ? "" : text)
        Group {
            if !shown.isEmpty {
                MarkdownView(shown).environment(\.fadesNewWords, writer.fades)
            } else if isStreaming || !text.isEmpty {
                TypingDots().padding(.vertical, 6)
            }
        }
        .onChange(of: text, initial: true) { take(text) }
        .onChange(of: isStreaming) { take(text) }
        .onDisappear { writer.stop() }
    }

    private func startsEmpty(_ text: String) -> Bool {
        guard isStreaming, !Writer.begun.contains(item.id), let scroller = focus?.scroller else { return false }
        return scroller.followsEnd && !scroller.isOpening && WordPace.isShortStart(text)
    }

    private func take(_ text: String) {
        guard writer.shown != nil || isStreaming else { return }
        writer.take(text, isFinished: !isStreaming, startsEmpty: startsEmpty(text), scroller: focus?.scroller)
        Writer.begun.insert(item.id)
    }
}

@MainActor
@Observable
private final class Writer {
    static var begun: Set<String> = []
    private(set) var shown: String?
    private(set) var fades = false
    @ObservationIgnored private var pace = WordPace()
    @ObservationIgnored private var beats: Task<Void, Never>?
    @ObservationIgnored private weak var scroller: ThreadScroller?

    func take(_ text: String, isFinished: Bool, startsEmpty: Bool, scroller: ThreadScroller?) {
        self.scroller = scroller
        if shown == nil, !startsEmpty { pace.showAll(text, isFinished: isFinished) } else { pace.take(text, isFinished: isFinished) }
        show()
        if !fades, !Motion.reduced { fades = true }
        write()
    }

    func stop() {
        beats?.cancel()
        beats = nil
        shown = nil
        fades = false
    }

    private func write() {
        guard beats == nil, pace.hasMore else { return }
        beats = Task { [weak self] in
            while !Task.isCancelled, let self, self.pace.hasMore {
                self.pace.step()
                self.show()
                try? await Task.sleep(for: WordPace.beat)
            }
            if !Task.isCancelled { self?.beats = nil }
        }
    }

    private func show() {
        guard shown != pace.shown else { return }
        scroller?.textGrows()
        shown = pace.shown
    }
}

extension EnvironmentValues {
    @Entry var fadesNewWords = false
}
