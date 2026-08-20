import XCTest
@testable import Vidi

final class NativePolicyTests: XCTestCase {
    func testTemporaryBlocksUseMonotonicTrustedServerTime() {
        let clock = TrustedPolicyClock(
            serverTime: Date(timeIntervalSince1970: 1_000),
            localReference: Date(timeIntervalSince1970: 2_000),
            uptimeReference: 50
        )

        XCTAssertEqual(
            clock.date(
                localDate: Date(timeIntervalSince1970: 100_000),
                uptime: 55
            ),
            Date(timeIntervalSince1970: 1_005)
        )
    }

    func testWallClockForwardAndBackwardChangesDoNotChangeTrustedTime() {
        let clock = TrustedPolicyClock(
            serverTime: Date(timeIntervalSince1970: 10_000),
            localReference: Date(timeIntervalSince1970: 20_000),
            uptimeReference: 100
        )

        XCTAssertEqual(
            clock.date(localDate: Date(timeIntervalSince1970: 99_999), uptime: 110),
            Date(timeIntervalSince1970: 10_010)
        )
        XCTAssertEqual(
            clock.date(localDate: Date(timeIntervalSince1970: 0), uptime: 110),
            Date(timeIntervalSince1970: 10_010)
        )
    }

    func testTemporaryBlockExpiresAtTheExactServerBoundary() {
        let serverTime = Date(timeIntervalSince1970: 1_000)
        let policy = NativePolicy(
            revision: 1,
            platform: "ios",
            serverTime: serverTime,
            apps: [NativePolicyApp(
                identifier: "com.example.student",
                displayName: nil,
                alwaysBlock: false,
                temporaryBlockUntil: Date(timeIntervalSince1970: 1_010)
            )]
        )

        let clock = TrustedPolicyClock(
            serverTime: serverTime,
            localReference: Date(timeIntervalSince1970: 2_000),
            uptimeReference: 0
        )
        XCTAssertEqual(
            policy.blockedBundleIdentifiers(
                using: clock,
                localDate: Date(timeIntervalSince1970: 2_000),
                uptime: 9
            ),
            ["com.example.student"]
        )
        XCTAssertTrue(
            policy.blockedBundleIdentifiers(
                using: clock,
                localDate: Date(timeIntervalSince1970: 2_000),
                uptime: 10
            ).isEmpty
        )
    }

    func testServerClockCanBeAheadOrBehindLocalClock() {
        let ahead = TrustedPolicyClock(
            serverTime: Date(timeIntervalSince1970: 5_000),
            localReference: Date(timeIntervalSince1970: 4_000),
            uptimeReference: 1
        )
        let behind = TrustedPolicyClock(
            serverTime: Date(timeIntervalSince1970: 3_000),
            localReference: Date(timeIntervalSince1970: 4_000),
            uptimeReference: 1
        )

        XCTAssertEqual(
            ahead.date(localDate: Date(timeIntervalSince1970: 4_500), uptime: 11),
            Date(timeIntervalSince1970: 5_010)
        )
        XCTAssertEqual(
            behind.date(localDate: Date(timeIntervalSince1970: 3_500), uptime: 11),
            Date(timeIntervalSince1970: 3_010)
        )
    }

    func testNativeBundleIdentifierIsNeverEnforceable() {
        let policy = NativePolicy(
            revision: 1,
            platform: "ios",
            serverTime: Date(timeIntervalSince1970: 1_000),
            apps: [
                NativePolicyApp(
                    identifier: "DEV.ILGAX.VIDI",
                    displayName: "Vidi",
                    alwaysBlock: true,
                    temporaryBlockUntil: nil
                ),
                NativePolicyApp(
                    identifier: "com.example.student",
                    displayName: "Student App",
                    alwaysBlock: true,
                    temporaryBlockUntil: nil
                ),
            ]
        )

        XCTAssertEqual(
            policy.blockedBundleIdentifiers(
                at: Date(timeIntervalSince1970: 1_000),
                protectedBundleIdentifier: "dev.ilgax.vidi"
            ),
            ["com.example.student"]
        )
    }
}
