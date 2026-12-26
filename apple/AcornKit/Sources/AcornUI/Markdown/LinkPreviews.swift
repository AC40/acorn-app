import SwiftUI

/// The titles and icons of web pages, asked for once a session. The server
/// reads the pages; a page never hears from this device.
@Observable
final class LinkPreviews {
    static let shared = LinkPreviews()

    struct Shown: Equatable {
        var title: String
        var site: String
        var icon: Image?
    }

    private var found: [String: Shown] = [:]
    @ObservationIgnored private var asked: Set<String> = []
    /// The server says they are off: nothing more is asked until that changes.
    @ObservationIgnored private var off = false

    private func key(_ url: URL, _ api: APIClient) -> String { api.baseURL.absoluteString + " " + url.absoluteString }

    func shown(_ url: URL, api: APIClient) -> Shown? { found[key(url, api)] }

    func load(_ url: URL, api: APIClient) async {
        let key = key(url, api)
        guard !off, found[key] == nil, asked.insert(key).inserted else { return }
        do {
            let p = try await api.linkPreview(url)
            let title = p.title.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !title.isEmpty else { return }
            var icon: Image?
            if let path = p.icon, path.hasPrefix("/"), let data = try? await api.download(serverPath: path) { icon = Pictures.decode(data, maxPixel: 64)?.image }
            if found.count > 600 {
                found = [:]
                asked = [] // or they would never be asked for again
            }
            found[key] = Shown(title: title, site: p.site, icon: icon)
        } catch {
            switch AcornError.from(error).code {
            case "previews_off": off = true; asked.remove(key)
            case "no_preview": break
            default: asked.remove(key) // offline: again when it next comes on screen
            }
        }
    }

    /// The switch in Settings changed.
    func changed(on: Bool) {
        off = !on
        asked = []
        if !on { found = [:] }
    }
}

extension EnvironmentValues {
    /// Links here may show their page's title: in a finished message, and
    /// not for a bot that must stay off the network.
    @Entry var linkPreviews = false
}

/// "Link titles" in Settings › Appearance. One switch for the server.
struct LinkPreviewSwitch: View {
    @Environment(AcornStore.self) private var store
    @State private var on: Bool?

    var body: some View {
        Toggle("Link previews", isOn: Binding(get: { on ?? false }, set: { set($0) }))
            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
            .disabled(on == nil)
            .accessibilityIdentifier("settings.linkPreviews")
            .task { do { on = try await store.api.linkPreviewsEnabled() } catch { store.report(error) } }
    }

    static let note = String(localized: "Your server reads the title and icon of a page that a message links to. The page sees the server's visit, not yours.")

    private func set(_ new: Bool) {
        let old = on
        on = new
        Task {
            do {
                try await store.api.setLinkPreviews(new)
                LinkPreviews.shared.changed(on: new)
            } catch {
                on = old
                store.report(error)
            }
        }
    }
}
