import unittest

from check_gosec_report import validation_errors


class GosecReportTests(unittest.TestCase):
    def test_clean_v230_report_passes(self):
        self.assertEqual(validation_errors({"Golang errors": {}, "Issues": []}, 0), [])

    def test_required_sections_cannot_be_missing(self):
        failures = validation_errors({}, 0)
        self.assertTrue(any("'Golang errors' is required" in item for item in failures))
        self.assertTrue(any("'Issues' is required" in item for item in failures))

    def test_package_load_errors_fail_even_when_scanner_exits_zero(self):
        report = {
            "Golang errors": {
                "pkg/auth/jwt.go": [{"error": "cannot decode export data"}],
            },
            "Issues": [],
        }
        failures = validation_errors(report, 0)
        self.assertTrue(any("could not load or type-check 1" in item for item in failures))

    def test_findings_fail_even_when_scanner_exits_zero(self):
        report = {
            "Golang errors": {},
            "Issues": [{"file": "cmd/tool/main.go", "line": 9, "rule_id": "G115", "details": "overflow"}],
        }
        failures = validation_errors(report, 0)
        self.assertTrue(any("reported 1 finding" in item for item in failures))

    def test_nonzero_scanner_exit_fails_without_findings(self):
        failures = validation_errors({"Golang errors": {}, "Issues": []}, 1)
        self.assertTrue(any("exited with status 1" in item for item in failures))

    def test_invalid_report_shapes_fail(self):
        self.assertTrue(validation_errors([], 0))
        self.assertTrue(validation_errors({"Golang errors": [], "Issues": []}, 0))


if __name__ == "__main__":
    unittest.main()
