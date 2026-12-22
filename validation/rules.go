package validation

import (
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/go-playground/validator/v10"
)

var (
	mobileRe = regexp.MustCompile(`^1[3-9]\d{9}$`)
	dateRe   = regexp.MustCompile(`^\d{8}$`)
)

// idCardWeights are the ISO 7064:1983.MOD 11-2 weights for the first 17 digits.
var idCardWeights = [17]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}

const idCardCheckChars = "10X98765432"

func validateMobile(fl validator.FieldLevel) bool {
	if fl.Field().Kind() != reflect.String {
		return false
	}
	return mobileRe.MatchString(fl.Field().String())
}

func validateIDCard(fl validator.FieldLevel) bool {
	if fl.Field().Kind() != reflect.String {
		return false
	}
	return validIDCard(fl.Field().String())
}

func validIDCard(s string) bool {
	if len(s) != 18 {
		return false
	}
	sum := 0
	for i := range 17 {
		c := s[i]
		if c < '0' || c > '9' {
			return false
		}
		sum += int(c-'0') * idCardWeights[i]
	}
	last := s[17]
	if last == 'x' {
		last = 'X'
	}
	if last != idCardCheckChars[sum%11] {
		return false
	}
	if !validIDCardBirthDate(s[6:14]) {
		return false
	}
	return true
}

func validIDCardBirthDate(s string) bool {
	if !dateRe.MatchString(s) {
		return false
	}
	birth, err := time.Parse("20060102", s)
	if err != nil {
		return false
	}
	if birth.Year() < 1900 {
		return false
	}
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	return !birth.After(today)
}

// builtInTagSet contains every validator/v10 built-in tag and alias, the
// project's own built-in rules, and structural/restricted tags that Register
// must not register.
var builtInTagSet = makeTagSet(`
alpha alphanum alphanumspace alphanumunicode alphaspace alphaunicode ascii
base32 base64 base64rawurl base64url
bcp47_language_tag bcp47_strict_language_tag bic bic_iso_9362_2014 boolean
btc_addr btc_addr_bech32 cidr cidrv4 cidrv6 cmyk contains containsany containsrune
country_code credit_card cron cve datauri datetime dir dirpath dns_rfc1035_label
duration e164 ein email endsnotwith endswith eq eq_ignore_case eqcsfield eqfield
eth_addr eth_addr_checksum eu_country_code
excluded_if excluded_unless excluded_with excluded_with_all excluded_without excluded_without_all
excludes excludesall excludesrune fieldcontains fieldexcludes file filepath fqdn
gt gtcsfield gte gtecsfield gtefield gtfield hexadecimal hexcolor hostname
hostname_label hostname_port hostname_rfc1123 hsl hsla html html_encoded http_url
https_url image ip ip4_addr ip6_addr ip_addr ipv4 ipv6 isbn isbn10 isbn13 iscolor
isdefault iso3166_1_alpha2 iso3166_1_alpha2_eu iso3166_1_alpha3 iso3166_1_alpha3_eu
iso3166_1_alpha_numeric iso3166_1_alpha_numeric_eu iso3166_2 iso4217 iso4217_numeric
issn json jwt latitude len longitude lowercase lt ltcsfield lte ltecsfield ltefield
ltfield luhn_checksum mac max md4 md5 mimetype min mongodb mongodb_connection_string
multibyte ne ne_ignore_case necsfield nefield noneof noneofci number numeric oneof
oneofci origin port postcode_iso3166_alpha2 postcode_iso3166_alpha2_field printascii
required required_if required_unless required_with required_with_all required_without
required_without_all rgb rgba ripemd128 ripemd160 semver sha256 sha384 sha512
skip_unless spicedb ssn startsnotwith startswith
tcp4_addr tcp6_addr tcp_addr tiger128 tiger160 tiger192 timezone
udp4_addr udp6_addr udp_addr uds_exists ulid unique unix_addr uppercase uri url
url_encoded urn_rfc2141 urn_rfc8141 uuid uuid3 uuid3_rfc4122 uuid4 uuid4_rfc4122
uuid5 uuid5_rfc4122 uuid7 uuid_rfc4122
mobile id_card
dive keys endkeys structonly omitzero omitempty omitnil nostructlevel
`)

func makeTagSet(names string) map[string]struct{} {
	fields := strings.Fields(names)
	set := make(map[string]struct{}, len(fields))
	for _, name := range fields {
		set[name] = struct{}{}
	}
	return set
}

func isBuiltInTag(tag string) bool {
	_, ok := builtInTagSet[tag]
	return ok
}
