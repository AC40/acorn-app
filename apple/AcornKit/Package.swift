// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "AcornKit",
    defaultLocalization: "en",
    platforms: [.macOS(.v26), .iOS(.v26)],
    products: [
        .library(name: "AcornKit", targets: ["AcornKit"]),
        .library(name: "AcornUI", targets: ["AcornUI"]),
        .library(name: "AcornFixtures", targets: ["AcornFixtures"]),
        .library(name: "AcornApple", targets: ["AcornApple"]),
    ],
    dependencies: [
        .package(path: "../AcornModules"),
    ],
    targets: [
        .target(
            name: "AcornKit",
            dependencies: [.product(name: "AcornWire", package: "AcornModules")],
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .target(
            name: "AcornUI",
            dependencies: ["AcornKit", .product(name: "AcornBlob", package: "AcornModules"), .product(name: "AcornTangram", package: "AcornModules"), .product(name: "AcornSpeech", package: "AcornModules")],
            resources: [
                .copy("Resources/Logos"),
                .copy("Resources/Drawing"),
                .copy("Resources/Demo"),
            ],
            swiftSettings: [
                .swiftLanguageMode(.v6),
                .defaultIsolation(MainActor.self),
            ]
        ),
        .target(
            name: "AcornApple",
            dependencies: ["AcornKit"],
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .target(
            name: "AcornFixtures",
            dependencies: ["AcornKit"],
            resources: [.copy("Fixtures")],
            swiftSettings: [
                .swiftLanguageMode(.v6),
                .defaultIsolation(MainActor.self),
            ]
        ),
        .target(
            name: "OffscreenWindow",
            path: "Tools/OffscreenWindow",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .executableTarget(
            name: "MacShots",
            dependencies: ["OffscreenWindow", "AcornKit", "AcornUI", "AcornApple", "AcornFixtures", "AppleFixtures"],
            path: "Tools/MacShots",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .executableTarget(
            name: "PhoneCheck",
            dependencies: ["AcornKit"],
            path: "Tools/PhoneCheck",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .executableTarget(
            name: "ThreadBench",
            dependencies: ["OffscreenWindow", "AcornKit", "AcornUI", "BenchKit"],
            path: "Tools/ThreadBench",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .executableTarget(
            name: "ActionBench",
            dependencies: ["AcornKit", "AcornUI", "AcornFixtures", "BenchKit"],
            path: "Tools/ActionBench",
            swiftSettings: [.swiftLanguageMode(.v6), .defaultIsolation(MainActor.self)]
        ),
        .target(
            name: "BenchKit",
            dependencies: ["AcornKit"],
            path: "Tools/BenchKit",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .target(
            name: "AppleFixtures",
            dependencies: ["AcornApple", "AcornKit"],
            path: "Tools/AppleFixtures",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .executableTarget(
            name: "AppleBridge",
            dependencies: ["AcornApple", "AcornKit", "AppleFixtures"],
            path: "Tools/AppleBridge",
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .testTarget(
            name: "AcornAppleTests",
            dependencies: ["AcornApple", "AcornKit", "AcornFixtures", "AppleFixtures"],
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .testTarget(
            name: "AcornKitTests",
            dependencies: ["AcornKit", "AcornUI", "AcornFixtures"],
            swiftSettings: [.swiftLanguageMode(.v6)]
        ),
        .testTarget(
            name: "AcornUISnapshotTests",
            dependencies: ["AcornKit", "AcornUI", "AcornFixtures", .product(name: "AcornSpeech", package: "AcornModules"), .product(name: "AcornTangram", package: "AcornModules")],
            exclude: ["Accepted"],
            swiftSettings: [
                .swiftLanguageMode(.v6),
                .defaultIsolation(MainActor.self),
            ]
        ),
    ]
)
