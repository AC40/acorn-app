import SwiftUI
import AcornKit

/// Whether the server looks for new prices of models.
struct PriceRefreshGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var settings: PriceSettings?
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: Space.m) {
            if let settings {
                SettingsGroup(String(localized: "Model prices")) {
                    SettingsRow(title: String(localized: "Update daily"),
                                subtitle: String(localized: "From the public list at models.dev.") + (settings.asOf.map { " " + String(localized: "Last updated \($0).") } ?? "")) {
                        Toggle("Update daily", isOn: Binding(get: { settings.refresh }, set: { save($0) }))
                            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss).accessibilityIdentifier("about.prices")
                    }
                }
            }
            if let error { ErrorMessageView(error) }
        }
        .multilineTextAlignment(.leading)
        .task { do { settings = try await store.priceSettings() } catch {
            // An older server has no such setting: the group is not there then.
            if !Task.isCancelled, error as? AcornError != .olderServer { self.error = AcornError.from(error) }
        } }
    }

    private func save(_ on: Bool) {
        let before = settings
        settings?.refresh = on
        error = nil
        Task {
            do { settings = try await store.savePriceSettings(PriceSettings(refresh: on)) } catch {
                settings = before
                self.error = AcornError.from(error)
            }
        }
    }
}
