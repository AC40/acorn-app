import SwiftUI

struct ReplyQuoteBar: View {
    var reply: ReplyRef
    var bot: Bot
    var onClose: () -> Void
    var onTap: () -> Void

    var body: some View {
        HStack(spacing: 8) {
            RoundedRectangle(cornerRadius: 1.5).fill(AcornColor.accent).frame(width: 3).frame(minHeight: 28)
            Button(action: onTap) {
                VStack(alignment: .leading, spacing: 1) {
                    Text("Reply to \(QuoteText.author(reply.author, bot: bot))")
                        .font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.accent)
                    Text(QuoteText.body(reply))
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(reply.quote == nil ? 1 : 3)
                        .multilineTextAlignment(.leading)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("Show the message")
            Button(action: onClose) { Image(systemName: "xmark") }
                .buttonStyle(.acornIcon(size: 22))
                .help("Don't reply (esc)")
                .accessibilityLabel("Cancel reply")
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(.horizontal, 10).padding(.vertical, 6)
        .accessibilityIdentifier("reply-bar")
    }
}

enum QuoteText {
    static func body(_ r: ReplyRef) -> String {
        if let q = r.quote, !q.isEmpty { return q }
        let text = PlainText.fromMarkdown(r.excerpt)
        return text.isEmpty ? String(localized: "Message") : text
    }

    static func author(_ a: Author, bot: Bot) -> String {
        switch a.type {
        case .user: return "you"
        case .bot: return a.id == bot.id || a.id == nil ? bot.name : (a.name ?? String(localized: "a bot (in place of a name)", defaultValue: "a bot"))
        case .routine: return a.name.map { String(localized: "routine \($0)") } ?? String(localized: "a routine")
        case .system: return "Acorn"
        }
    }
}

struct QuoteBox: View {
    var title: String
    var text: String
    var isCode = false
    var lines: Int

    var body: some View {
        HStack(spacing: 7) {
            RoundedRectangle(cornerRadius: 1.5).fill(AcornColor.accent.opacity(0.7)).frame(width: 3)
            VStack(alignment: .leading, spacing: 1) {
                QuoteSourceLine(text: title)
                    .font(.acornMicro.weight(.semibold)).foregroundStyle(AcornColor.accent)
                Text(text).font(isCode ? .system(size: 11, design: .monospaced) : .acornCaption)
                    .foregroundStyle(AcornColor.inkSecondary).lineLimit(lines).multilineTextAlignment(.leading)
            }
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(.horizontal, 8).padding(.vertical, 5)
        .acornSurface(AcornColor.sunken.opacity(0.7), radius: Radius.m, stroke: .clear)
        .contentShape(Rectangle())
    }
}

struct QuotedReply: View {
    var reply: ReplyRef
    var bot: Bot
    var onTap: () -> Void

    var body: some View {
        Button(action: onTap) {
            QuoteBox(title: QuoteText.author(reply.author, bot: bot).capitalizedFirst, text: QuoteText.body(reply), lines: reply.quote == nil ? 2 : 6)
        }
        .buttonStyle(.plain)
        .help("Show the message")
        .accessibilityLabel("Reply to \(QuoteText.author(reply.author, bot: bot)): \(reply.excerpt)")
        .accessibilityHint("Shows the quoted message")
    }
}
