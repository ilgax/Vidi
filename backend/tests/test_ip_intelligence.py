"""
Unit tests for ip_intelligence.py — IP classification and response parsing.
"""

import pytest

from app.services.ip_intelligence import _classify, _parse_response, IPInfo


class TestClassify:
    def test_tor_first(self):
        data = {"is_tor": True, "is_vpn": False, "is_datacenter": False, "asn": "AS12345"}
        assert _classify(data) == "tor"

    def test_vpn_second(self):
        data = {"is_tor": False, "is_vpn": True, "is_datacenter": False, "asn": "AS12345"}
        assert _classify(data) == "vpn"

    def test_datacenter_third(self):
        data = {"is_tor": False, "is_vpn": False, "is_datacenter": True, "asn": "AS12345"}
        assert _classify(data) == "datacenter"

    def test_residential_with_asn(self):
        data = {"is_tor": False, "is_vpn": False, "is_datacenter": False, "asn": "AS12345"}
        assert _classify(data) == "residential"

    def test_unknown_no_asn(self):
        data = {"is_tor": False, "is_vpn": False, "is_datacenter": False, "asn": None}
        assert _classify(data) == "unknown"


class TestParseResponse:
    def test_full_response(self):
        data = {
            "is_vpn": False,
            "is_tor": False,
            "is_datacenter": False,
            "asn": {"asn": 13335},
            "location": {"country_code": "TR"},
        }
        info = _parse_response("1.2.3.4", data)
        assert info.ip == "1.2.3.4"
        assert info.asn == "13335"
        assert info.country == "TR"
        assert info.ip_type == "residential"
        assert not info.is_vpn
        assert not info.is_tor

    def test_vpn_response(self):
        data = {
            "is_vpn": True,
            "is_tor": False,
            "is_datacenter": True,
            "asn": {"asn": "AS209"},
            "location": {"country_code": "US"},
        }
        info = _parse_response("5.6.7.8", data)
        assert info.ip_type == "vpn"
        assert info.is_vpn
        assert info.is_datacenter

    def test_missing_location(self):
        data = {
            "is_vpn": False,
            "is_tor": False,
            "is_datacenter": True,
            "asn": None,
            "location": None,
        }
        info = _parse_response("10.0.0.1", data)
        assert info.country == ""
        assert info.asn == ""
        assert info.ip_type == "datacenter"

    def test_asn_as_string(self):
        data = {
            "is_vpn": False,
            "is_tor": False,
            "is_datacenter": False,
            "asn": {"asn": "AS13335"},
            "location": {"country_code": "NL"},
        }
        info = _parse_response("1.1.1.1", data)
        assert info.asn == "AS13335"
