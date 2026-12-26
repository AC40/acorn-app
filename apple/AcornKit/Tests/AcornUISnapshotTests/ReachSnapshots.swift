import SwiftUI
import Testing
@testable import AcornUI
import AcornFixtures
@testable import AcornKit

@Suite("Forms of the channels")
struct ChannelFormTests {
    @Test func aBotGetsAnAddressBesideTheUsers() {
        #expect(MailChannelSheet.suggestion(for: "anna@example.com") == "anna+bot@example.com")
    }

    @Test func aTokenOfSlackHasItsBeginningAndMore() {
        #expect(!SlackSetupSheet.fits("xoxb-", "xoxb-") && SlackSetupSheet.fits(" xoxb-1 ", "xoxb-") && !SlackSetupSheet.fits("xapp-1", "xoxb-"))
    }
}

/// The pages for the ways to reach bots: ntfy, channels, connections.
@MainActor
@Suite("Reach", .serialized, .pictures)
struct ReachSnapshots {
    static let page = CGSize(width: Snapshot.platform == "macos" ? 620 : 375, height: 1100)

    func shoot(_ name: String, width: CGFloat? = nil, @ViewBuilder _ view: @escaping () -> some View) async {
        let app = await Stage.app()
        await Snapshot.record("\(Snapshot.platform)-\(name)", size: CGSize(width: width ?? Self.page.width, height: Self.page.height), settle: 0.8) {
            ScrollView { view().padding(20) }.background(AcornColor.canvas).environment(app).environment(app.store!)
        }
    }

    @Test func ntfy() async {
        await shoot("settings-ntfy") { NtfySettingsView() }
        await shoot("settings-ntfy-narrow", width: 400) { NtfySettingsView() }
    }

    @Test func mailCardWithFiles() async throws {
        let json = #"{"id":"mf","botId":"b","threadId":"t","title":"Send a mail to kim@example.com","kind":"mail","server":"acorn","tool":"mailbox_send","summary":"send a mail to kim@example.com","input":{"from":"anna@example.com","to":["kim@example.com"],"bcc":["lee@example.com"],"subject":"The offer","text":"Dear Kim,\n\nhere is the offer.\n\nAnna","files":[{"id":"f1","name":"Offer for the new kitchen, second version.pdf","mimeType":"application/pdf","size":1254000,"url":"/api/uploads/f1"},{"id":"f2","name":"Prices.csv","mimeType":"text/csv","size":2100,"url":"/api/uploads/f2"}]},"warnings":[{"kind":"leaves","text":"Sends Offer for the new kitchen, second version.pdf (1.2 MB), Prices.csv (2 KB)"},{"kind":"sends","text":"Sends to 2 people (1 in Bcc) in your name"}],"risk":"medium","options":[{"id":"allow_once","name":"Allow once","kind":"allow_once"},{"id":"deny","name":"Deny","kind":"deny"}],"state":"pending","createdAt":"2026-03-04T09:00:00Z","editable":"email"}"#
        let r = try AcornJSON.decoder.decode(ApprovalRequest.self, from: Data(json.utf8))
        await shoot("mail-card-files", width: 400) { ApprovalCard(request: r) }
    }

    static let mail = #"{"accounts":[{"id":"mac_1","address":"anna@example.com","name":"Home","auth":"password","imap":{"host":"imap.example.com","port":993,"security":"tls"},"smtp":{"host":"smtp.example.com","port":587,"security":"starttls"},"sending":"on","botIds":[],"createdAt":"2026-03-04T09:00:00Z","status":{"state":"ok"}}],"keepDays":90,"keepChoices":[30,90]}"#

    @Test func mailChannelSheet() async throws {
        let app = await Stage.app()
        let p = Snapshot.platform
        app.store?.mail = try AcornJSON.decoder.decode(MailOverview.self, from: Data(#"{"accounts":[]}"#.utf8))
        await Snapshot.record("\(p)-mail-channel-no-account", size: Stage.sheet, schemes: .light, settle: 0.8) {
            MailChannelSheet(channel: nil) {}.environment(app).environment(app.store!)
        }
        app.store?.mail = try AcornJSON.decoder.decode(MailOverview.self, from: Data(Self.mail.utf8))
        await Snapshot.record("\(p)-mail-channel", size: Stage.sheet, settle: 0.8) {
            MailChannelSheet(channel: nil) {}.environment(app).environment(app.store!)
        }
    }

    static let slack = #"[{"id":"s1","kind":"slack","name":"Acme","botId":"bot_pip","enabled":true,"status":{"state":"needs_link","message":"Send the code to the app in Slack to link your account."},"slack":{"team":"Acme","botName":"pip","user":null,"openUrl":"https://slack.com/app_redirect?app=A1&team=T1","linkCode":"k3m9xq7rtw2h","linkExpiresAt":"2099-03-04T09:30:00Z","sendNotifications":true},"createdAt":"2026-03-04T09:00:00Z","updatedAt":"2026-03-04T09:00:00Z"},{"id":"s2","kind":"slack","name":"Harbor Studio","botId":"bot_pip","enabled":true,"status":{"state":"connected"},"slack":{"team":"Harbor Studio","botName":"pip","user":{"id":"U1","name":"Harbor Studio","linkedAt":"2026-03-04T09:00:00Z"},"openUrl":null,"sendNotifications":true},"createdAt":"2026-03-04T09:00:00Z","updatedAt":"2026-03-04T09:00:00Z"}]"#

    @Test func slackChannel() async throws {
        let app = await Stage.app(), store = app.store!
        store.channels = try AcornJSON.decoder.decode([Channel].self, from: Data(Self.slack.utf8))
        let p = Snapshot.platform
        for (name, id) in [("link", "s1"), ("linked", "s2")] {
            await Snapshot.record("\(p)-slack-card-\(name)", size: CGSize(width: 400, height: 760), settle: 0.8) {
                ChannelCard(channelId: id) { _ in }.padding(20).background(AcornColor.canvas).environment(app).environment(store)
            }
            await Snapshot.record("\(p)-slack-sheet-\(name)", size: Stage.sheet, schemes: .light, settle: 0.8) {
                SlackSetupSheet(createdId: id).environment(app).environment(store)
            }
        }
        await Snapshot.record("\(p)-slack-sheet", size: CGSize(width: Stage.sheet.width, height: 1100), settle: 0.8) {
            SlackSetupSheet().environment(app).environment(store)
        }
    }

    static let calendars = #"{"accounts":[{"id":"c","name":"Fastmail","provider":"fastmail","server":"https://caldav.fastmail.com","user":"anna@example.com","botIds":[],"defaultCalendar":"h","calendars":[{"id":"h","name":"Home"},{"id":"w","name":"Work"},{"id":"o","name":"Holidays","readOnly":true}],"status":{"state":"ok"}},{"id":"d","name":"iCloud","provider":"icloud","server":"https://caldav.icloud.com","user":"anna@example.com","botIds":[],"defaultCalendar":"h","calendars":[{"id":"h","name":"Family"}],"status":{"state":"sign_in","message":"The server does not accept the password any more."}}],"providers":[{"id":"icloud","name":"iCloud","server":"https://caldav.icloud.com","userLabel":"Apple Account","passwordUrl":"https://account.apple.com/account/manage","steps":["Open your Apple Account page and sign in.","Choose App-Specific Passwords, then add one with the name “Acorn”.","Copy the password and paste it here."]},{"id":"fastmail","name":"Fastmail","server":"https://caldav.fastmail.com","userLabel":"Email address","steps":["Open the page for app passwords."]},{"id":"other","name":"Other","server":"","userLabel":"User name","steps":[]}]}"#

    @Test func calendarAccounts() async throws {
        let app = await Stage.app(), store = app.store!
        store.calendarAccounts = try AcornJSON.decoder.decode(CalendarOverview.self, from: Data(Self.calendars.utf8))
        let p = Snapshot.platform
        await Snapshot.record("\(p)-calendar-accounts", size: CGSize(width: 400, height: 420), settle: 0.8) {
            CalendarAccountsGroup { _ in }.padding(20).background(AcornColor.canvas).environment(app).environment(store)
        }
        await Snapshot.record("\(p)-calendar-account-new", size: Stage.sheet, settle: 0.8) {
            CalendarAccountSheet().environment(app).environment(store)
        }
        await Snapshot.record("\(p)-calendar-account", size: Stage.sheet, settle: 0.8) {
            CalendarAccountSheet(account: store.calendarAccounts?.accounts.last).environment(app).environment(store)
        }
    }
}
