import SwiftUI

/// A mail or message before it goes out: who gets it and all of its text,
/// never cut and never in a box that scrolls. A yes is for every line.
struct OutgoingText: View {
    var lines: [OutgoingLine]
    /// Everybody who gets it.
    var people: [String]
    var text: String

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            ForEach(lines, id: \.label) { $0 }
            Text(text).font(.acornCallout).foregroundStyle(AcornColor.ink).textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.top, 3)
            // Beside the buttons, the first lines of a long text are out of sight.
            if text.count > 300 {
                Divider().padding(.vertical, 3)
                Label("Goes to \(people.joined(separator: ", "))", systemImage: "paperplane").font(.acornCaption.weight(.medium))
                    .foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(10)
    }
}

struct OutgoingLine: View {
    var label: String
    var value: String
    var note: LocalizedStringKey?

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(label).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).frame(width: textScaled(48), alignment: .leading)
            VStack(alignment: .leading, spacing: 1) {
                Text(value).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                if let note { Text(note).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary) }
            }
        }
        .accessibilityElement(children: .combine)
    }
}

/// What a request about Apple data will do.
struct AppleRequestPreview: View {
    var request: ApprovalRequest

    private var outgoing: OutgoingText? {
        guard request.sendsText, let input = request.input, let text = input["text"]?.stringValue else { return nil }
        func values(_ key: String) -> [String] {
            (input[key]?.arrayValue?.compactMap(\.stringValue) ?? [input[key]?.stringValue].compactMap(\.self)).filter { !$0.isEmpty }
        }
        let lines = [("to", String(localized: "To")), ("cc", String(localized: "Cc")), ("bcc", String(localized: "Bcc")),
                     ("from", String(localized: "From")), ("subject", String(localized: "Subject"))].compactMap { key, label -> OutgoingLine? in
            let found = values(key)
            return found.isEmpty ? nil : OutgoingLine(label: label, value: found.joined(separator: ", "))
        }
        return OutgoingText(lines: lines, people: ["to", "cc", "bcc"].flatMap(values), text: text)
    }

    var body: some View {
        Group {
            if let outgoing { outgoing } else {
                Text(request.preview ?? "").font(.acornCallout).foregroundStyle(AcornColor.ink).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(10)
            }
        }
        .acornSurface(AcornColor.sunken.opacity(0.6), radius: Radius.m)
    }
}
