import CoreGraphics
import SwiftUI

/// Draws the Markdown of a chat as a PDF with pages. Message by message, so
/// that also a long chat needs little memory and can be stopped.
@MainActor
enum ChatPDF {
    /// Letter in the US, A4 elsewhere.
    static var paper: CGSize {
        Locale.current.measurementSystem == .us ? CGSize(width: 612, height: 792) : CGSize(width: 595, height: 842)
    }
    static let margin: CGFloat = 48

    static func write(_ markdown: String, to file: URL, paper: CGSize = paper, progress: (Double) -> Void = { _ in }) async throws {
        var box = CGRect(origin: .zero, size: paper)
        guard let ctx = CGContext(file as CFURL, mediaBox: &box, nil) else {
            throw AcornError(code: "pdf_failed", message: String(localized: "The PDF could not be made."))
        }
        var pages = Pages(ctx: ctx, paper: paper)
        let parts = split(markdown)
        do {
            for (i, part) in parts.enumerated() {
                try Task.checkCancellation()
                progress(Double(i) / Double(parts.count))
                // The app stays usable meanwhile.
                await Task.yield()
                let view = MarkdownView(part)
                    .environment(\.markdownDocument, true)
                    .environment(\.onPaper, true)
                    .frame(width: paper.width - 2 * margin, alignment: .leading)
                    .padding(.bottom, 12)
                    .environment(\.colorScheme, .light)
                ImageRenderer(content: view).render { size, draw in pages.place(size.height, draw) }
            }
        } catch {
            pages.close()
            try? FileManager.default.removeItem(at: file)
            throw error
        }
        pages.close()
    }

    /// Fills page after page from the top.
    @MainActor private struct Pages {
        let ctx: CGContext
        let paper: CGSize
        private var used: CGFloat = 0
        private var number = 0
        private var room: CGFloat { paper.height - 2 * ChatPDF.margin }

        init(ctx: CGContext, paper: CGSize) {
            self.ctx = ctx
            self.paper = paper
        }

        mutating func place(_ height: CGFloat, _ draw: (CGContext) -> Void) {
            guard height > 0 else { return }
            if number == 0 || (used > 0 && height > room - used && (height <= room || room - used < 120)) { next() }
            // What is taller than a page goes on over the next ones.
            var done: CGFloat = 0
            while true {
                let shown = min(height - done, room - used)
                ctx.saveGState()
                ctx.clip(to: CGRect(x: 0, y: paper.height - ChatPDF.margin - used - shown, width: paper.width, height: shown))
                ctx.translateBy(x: ChatPDF.margin, y: paper.height - ChatPDF.margin - used - height + done)
                draw(ctx)
                ctx.restoreGState()
                done += shown
                used += shown
                if height - done < 0.5 { return }
                next()
            }
        }

        private mutating func next() {
            if number > 0 { ctx.endPDFPage() }
            ctx.beginPDFPage(nil)
            number += 1
            used = 0
            let label = Text("\(number)").font(.system(size: 9)).foregroundStyle(Color.gray)
            ImageRenderer(content: label).render { size, draw in
                ctx.saveGState()
                ctx.translateBy(x: (paper.width - size.width) / 2, y: ChatPDF.margin / 2)
                draw(ctx)
                ctx.restoreGState()
            }
        }

        mutating func close() {
            if number > 0 { ctx.endPDFPage() }
            ctx.closePDF()
        }
    }

    // MARK: Parts

    private static let longest = 1200
    private static let codeLines = 40

    /// Cuts Markdown where a page may end: between paragraphs, never in one,
    /// and never between the name of a writer and the first words.
    static func split(_ markdown: String) -> [String] {
        var parts: [String] = [], now = ""
        for p in paragraphs(markdown) {
            let starts = isHead(p)
            if now.isEmpty { now = p; continue }
            if !endsWithHead(now), starts || now.count + p.count > longest {
                parts.append(now)
                now = p
            } else { now += "\n\n" + p }
        }
        if !now.isEmpty { parts.append(now) }
        return parts
    }

    /// "**Ada** · 15:04" or the heading of a day.
    private static func isHead(_ p: String) -> Bool {
        p.hasPrefix("## ") || (p.hasPrefix("**") && !p.contains("\n") && p.contains("** · "))
    }

    private static func endsWithHead(_ part: String) -> Bool {
        isHead(part.components(separatedBy: "\n\n").last ?? part)
    }

    private static func paragraphs(_ text: String) -> [String] {
        var out: [String] = [], lines: [String] = [], fence: CodeFence?
        func flush() {
            guard !lines.isEmpty else { return }
            // A list goes on after an empty line.
            if lines[0].first?.isWhitespace == true, let last = out.popLast() {
                out.append(last + "\n\n" + lines.joined(separator: "\n"))
            } else { out.append(lines.joined(separator: "\n")) }
            lines = []
        }
        for line in text.components(separatedBy: "\n") {
            if let open = fence {
                lines.append(line)
                if open.closes(line) { fence = nil; flush() }
                else if lines.count > codeLines {
                    // Long code: the next piece is a block of its own.
                    let first = lines[0]
                    lines.append(open.marks)
                    flush()
                    lines = [first]
                }
            } else if let opened = CodeFence(line) {
                if !line.hasPrefix("    ") { flush() }
                lines.append(line)
                fence = opened
            } else if line.allSatisfy(\.isWhitespace) { flush() } else { lines.append(line) }
        }
        flush()
        return out
    }
}
