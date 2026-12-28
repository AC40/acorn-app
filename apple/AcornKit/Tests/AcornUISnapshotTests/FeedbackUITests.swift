import AcornBlob
import AcornFixtures
import AcornKit
import ImageIO
import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("Feedback UI", .serialized)
struct FeedbackUITests {
    @Test func worksDuringTheFirstSetup() async {
        let app = await Stage.app()
        #expect(app.canPerform(.feedback))
        app.isOnboarding = true
        #expect(app.perform(.feedback) && app.showsFeedback)
    }

    @Test func aDraftNeedsWords() {
        var d = FeedbackDraft()
        #expect(!d.canSend)
        d.text = " \n"
        #expect(!d.canSend)
        d.text = " It broke. \n"
        d.contact = "  "
        #expect(d.canSend)
        let r = d.report(.init(version: "1", system: "macOS 26.1", device: "Mac"))
        #expect(r.text == "It broke." && r.contact == nil)
        d.text = String(repeating: "a", count: FeedbackReport.maxText + 1)
        #expect(!d.canSend)
    }

    @Test func picturesFit() throws {
        let side = 3000
        var bytes = [UInt8](repeating: 0, count: side * side * 4)
        var x: UInt32 = 1
        for i in bytes.indices { x = x &* 1_664_525 &+ 1_013_904_223; bytes[i] = UInt8(x >> 24) }
        let space = CGColorSpace(name: CGColorSpace.sRGB)!
        let made = bytes.withUnsafeMutableBytes { p in
            CGContext(data: p.baseAddress, width: side, height: side, bitsPerComponent: 8, bytesPerRow: side * 4, space: space, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)?.makeImage()
        }
        let image = try #require(made)
        let png = try #require(ImageMarkup.encode(image, jpeg: false))
        let jpeg = try #require(FeedbackSheet.redrawnWithoutMetadata(png))
        #expect(jpeg.count <= FeedbackReport.maxPicture)
        #expect(jpeg.prefix(3) == Data([0xFF, 0xD8, 0xFF]))
        #expect(FeedbackSheet.redrawnWithoutMetadata(Data("no picture".utf8)) == nil)
    }

    @Test func aPictureThatAlreadyFitsStillLosesItsPlace() throws {
        func hasPlace(_ jpeg: Data) throws -> Bool {
            let source = try #require(CGImageSourceCreateWithData(jpeg as CFData, nil))
            let properties = try #require(CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any])
            return properties[kCGImagePropertyGPSDictionary] != nil
        }
        let made = CGContext(data: nil, width: 40, height: 30, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                             bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)?.makeImage()
        let gps: [CFString: Any] = [kCGImagePropertyGPSLatitude: 52.5, kCGImagePropertyGPSLatitudeRef: "N",
                                    kCGImagePropertyGPSLongitude: 13.4, kCGImagePropertyGPSLongitudeRef: "E"]
        let photo = NSMutableData()
        let writer = try #require(CGImageDestinationCreateWithData(photo, "public.jpeg" as CFString, 1, nil))
        CGImageDestinationAddImage(writer, try #require(made), [kCGImagePropertyGPSDictionary: gps] as CFDictionary)
        try #require(CGImageDestinationFinalize(writer))
        #expect(try hasPlace(photo as Data))
        let sent = try #require(FeedbackSheet.redrawnWithoutMetadata(photo as Data))
        #expect(try !hasPlace(sent))
    }
}

@Suite("Feedback pictures", .serialized, .pictures)
struct FeedbackPictures {
    @Test func pictures() async throws {
        let app = await Stage.app()
        let store = try #require(app.store)
        #if os(macOS)
        let p = "macos", size = CGSize(width: 500, height: 520)
        #else
        let p = "ios", size = CGSize(width: 402, height: 780)
        #endif
        let project = UsageNumbers.Project(app: "A", namespace: "n")
        let suite = "feedback-pictures-\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite)!
        defaults.removePersistentDomain(forName: suite)
        let numbers = UsageNumbers(project: project, defaults: defaults)
        let mark = try #require(Snapshot.renderPure(AcornAppIcon(style: .iOS), size: CGSize(width: 900, height: 500)))
        let picture = try #require(ImageMarkup.encode(mark, jpeg: false).flatMap(FeedbackSheet.redrawnWithoutMetadata))
        for (name, theme, scale) in [("acorn", AcornTheme.acorn, 1.0), ("glass", .glass, 1.0), ("quiet", .quiet, 1.0), ("large", .acorn, 1.5)] as [(String, AcornTheme, CGFloat)] {
            func shot(_ state: String, _ s: CGSize? = nil, @ViewBuilder _ v: () -> some View) async {
                await Snapshot.record("\(p)-feedback-\(state)-\(name)", size: s ?? size, schemes: name == "acorn" ? .both : .light, look: Look(theme: theme, scale: scale)) {
                    v().environment(app).environment(store).font(TextScale.font(size: 13, weight: nil, design: nil))
                }
            }
            app.feedbackDraft = FeedbackDraft()
            await shot("empty") { FeedbackSheet() }
            app.feedbackDraft = FeedbackDraft(kind: .idea, text: "I want to pin a bot to the top of the list, so that it stays there.", contact: "Tom", picture: picture, diagnostics: "App\n")
            await shot("full", CGSize(width: size.width, height: 820)) { FeedbackSheet(error: AcornError(code: "x", message: "You're offline.", hint: "Your text stays here. Try again later.")) }
            await shot("thanks") { FeedbackSheet(sent: true) }
            await shot("group", CGSize(width: p == "macos" ? 620 : 402, height: 260 * scale)) { HelpAcornGroup(numbers: numbers).padding(20) }
            await shot("question", CGSize(width: p == "macos" ? 500 : 402, height: 230 * scale)) { NumbersQuestion(numbers: numbers).padding(20) }
        }
        app.feedbackDraft = FeedbackDraft()
        let setup = await Stage.app()
        setup.onboarding.step = .connect
        for (name, scale) in [("", 1), ("-large", 1.5)] as [(String, CGFloat)] {
            await Snapshot.record("\(p)-feedback-setup\(name)", size: p == "macos" ? CGSize(width: 900, height: 680) : CGSize(width: 402, height: 874), schemes: .light, settle: 1.2, look: Look(scale: scale)) { OnboardingView().environment(setup).dynamicTypeSize(scale > 1 ? .accessibility2 : .large) }
        }
        await Snapshot.record("\(p)-feedback-about", size: CGSize(width: p == "macos" ? 620 : 402, height: 720), schemes: .light) { AboutView().padding(24).environment(app).environment(store) }
    }
}
