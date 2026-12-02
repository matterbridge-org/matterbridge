package btelegrammt

// The link checks the Bot API's Markdown parse modes apply to link targets. Ported from
// TDLib, which the Bot API server runs: LinkManager::check_link_impl, get_link_user_id,
// get_link_custom_emoji_id and get_link_formatted_date (td/telegram/LinkManager.cpp),
// parse_url and HttpUrl::get_url (tdutils/td/utils/HttpUrl.cpp), and
// FormattedDate::get_date_flags (td/telegram/FormattedDate.cpp).

import (
	"errors"
	"net/netip"
	"strconv"
	"strings"
)

const maxUserID = 1<<40 - 1

var errBadLink = errors.New("invalid link")

type parsedURL struct {
	https         bool
	userinfo      string
	host          string
	ipv6          bool
	specifiedPort int
	query         string
}

// url returns the link in its normal form, as HttpUrl::get_url.
func (u parsedURL) url() string {
	var b strings.Builder

	if u.https {
		b.WriteString("https://")
	} else {
		b.WriteString("http://")
	}

	if u.userinfo != "" {
		b.WriteString(u.userinfo)
		b.WriteByte('@')
	}

	b.WriteString(u.host)

	if u.specifiedPort > 0 {
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(u.specifiedPort))
	}

	b.WriteString(u.query)

	return b.String()
}

// parseURL parses [https?://][userinfo@]host[:port][query] as TDLib's parse_url, with HTTP
// as the default protocol.
func parseURL(url string) (parsedURL, error) {
	var u parsedURL

	https, rest, err := splitProtocol(url)
	if err != nil {
		return u, err
	}

	u.https = https

	hostEnd := indexAnyOrLen(rest, "/?#")
	userinfoHostPort, query := rest[:hostEnd], rest[hostEnd:]

	userinfoHost, port, err := splitPort(userinfoHostPort)
	if err != nil {
		return u, err
	}

	userinfo, host := "", userinfoHost
	if at := strings.LastIndexByte(userinfoHost, '@'); at >= 0 {
		userinfo, host = userinfoHost[:at], userinfoHost[at+1:]
	}

	u.ipv6, err = isIPv6Host(host)
	if err != nil || host == "" || host == "." {
		return u, errBadLink
	}

	u.host, u.userinfo, u.specifiedPort, u.query = asciiLower(host), userinfo, port, normalQuery(query)

	if !validHost(u.host, u.ipv6) || (!u.ipv6 && !validURLPart(u.userinfo, true)) {
		return u, errBadLink
	}

	return u, nil
}

// isIPv6Host reports whether a host is an IPv6 address in brackets, and refuses one that
// is bracketed but not a valid address.
func isIPv6Host(host string) (bool, error) {
	if host == "" || host[0] != '[' || host[len(host)-1] != ']' {
		return false, nil
	}

	addr, err := netip.ParseAddr(host[1 : len(host)-1])
	if err != nil || !addr.Is6() || addr.Zone() != "" {
		return false, errBadLink
	}

	return true, nil
}

// validHost checks the characters of a lowercased host.
func validHost(host string, ipv6 bool) bool {
	if !ipv6 {
		return validURLPart(host, false)
	}

	for i := 1; i+1 < len(host); i++ {
		c := host[i]
		if c != ':' && c != '.' && !isDigit(c) && (c < 'a' || c > 'f') {
			return false
		}
	}

	return true
}

// splitProtocol returns whether a URL is HTTPS and the URL without its protocol. Without
// one, it's HTTP.
func splitProtocol(url string) (bool, string, error) {
	protocolEnd := indexAnyOrLen(url, ":/?#@[]")
	if !strings.HasPrefix(url[protocolEnd:], "://") {
		return false, url, nil
	}

	switch asciiLower(url[:protocolEnd]) {
	case "http":
		return false, url[protocolEnd+3:], nil
	case "https":
		return true, url[protocolEnd+3:], nil
	default:
		return false, url, errBadLink
	}
}

// splitPort splits [userinfo@]host[:port] into [userinfo@]host and the port, 0 when none
// is given.
func splitPort(userinfoHostPort string) (string, int, error) {
	colon := len(userinfoHostPort) - 1
	for colon > 0 && strings.IndexByte(":]@", userinfoHostPort[colon]) < 0 {
		colon--
	}

	if colon <= 0 || userinfoHostPort[colon] != ':' {
		return userinfoHostPort, 0, nil
	}

	portText := userinfoHostPort[colon+1:]
	for len(portText) > 1 && portText[0] == '0' {
		portText = portText[1:]
	}

	port, ok := toIntegerSafe(portText, 32)
	if !ok || port <= 0 || port > 65535 {
		return "", 0, errBadLink
	}

	return userinfoHostPort[:colon], int(port), nil
}

// normalQuery drops trailing spaces, makes the query start with "/" and percent-encodes
// control characters and spaces.
func normalQuery(query string) string {
	for query != "" && isSpace(query[len(query)-1]) {
		query = query[:len(query)-1]
	}

	if query == "" {
		query = "/"
	}

	var b strings.Builder

	if query[0] != '/' {
		b.WriteByte('/')
	}

	const hexDigits = "0123456789ABCDEF"

	for i := range len(query) {
		c := query[i]
		if c <= ' ' {
			b.WriteByte('%')
			b.WriteByte(hexDigits[c/16])
			b.WriteByte(hexDigits[c%16])

			continue
		}

		b.WriteByte(c)
	}

	return b.String()
}

// validURLPart reports whether a host or userinfo has only the characters RFC 3986
// allows there, valid percent escapes or UTF-8.
func validURLPart(part string, allowColon bool) bool {
	for i := 0; i < len(part); i++ {
		c := part[i]
		if isAlnum(c) || strings.IndexByte(".-_!$,~*'();&+=", c) >= 0 || (allowColon && c == ':') {
			continue
		}

		if c == '%' {
			if isHexDigit(byteAt(part, i+1)) && isHexDigit(byteAt(part, i+2)) {
				i += 2

				continue
			}

			return false
		}

		if c < 0x80 {
			return false
		}
	}

	return true
}

// checkedLink returns a link target in its normal form, or "" if the Bot API refuses it.
func checkedLink(link string) string {
	scheme := ""

	for _, prefix := range []string{"tg", "ton", "tonsite"} {
		if hasPrefixFold(link, prefix+":") {
			scheme, link = prefix, link[len(prefix)+1:]

			break
		}
	}

	if scheme != "" {
		link = strings.TrimPrefix(link, "//")
	}

	u, err := parseURL(link)
	if err != nil {
		return ""
	}

	if scheme == "" {
		if !strings.Contains(u.host, ".") && !u.ipv6 {
			return ""
		}

		return u.url()
	}

	if hasPrefixFold(link, "http://") {
		return ""
	}

	return checkedAppLink(scheme, u)
}

// checkedAppLink returns a tg:, ton: or tonsite: link in its normal form, or "".
func checkedAppLink(scheme string, u parsedURL) string {
	if u.https || u.userinfo != "" || u.specifiedPort != 0 || u.ipv6 {
		return ""
	}

	query := u.query
	if len(query) > 1 && query[1] == '?' {
		query = query[1:]
	}

	for i := range len(u.host) {
		c := u.host[i]
		if !isAlnum(c) && c != '-' && c != '_' && (scheme != "tonsite" || c != '.') {
			return ""
		}
	}

	return scheme + "://" + u.host + query
}

// linkUserID returns the user of a tg://user?id= link, or 0.
func linkUserID(url string) int64 {
	query, ok := tgLinkQuery(asciiLower(url), "user")
	if !ok {
		return 0
	}

	value, found := queryValue(query, "id")
	if !found {
		return 0
	}

	id, ok := toIntegerSafe(value, 64)
	if !ok || id <= 0 || id > maxUserID {
		return 0
	}

	return id
}

// linkCustomEmojiID returns the emoji of a tg://emoji?id= link.
func linkCustomEmojiID(url string) (int64, bool) {
	query, ok := tgLinkQuery(url, "emoji")
	if !ok {
		return 0, false
	}

	value, found := queryValue(query, "id")
	if !found {
		return 0, false
	}

	id, ok := toIntegerSafe(value, 64)
	if !ok || id == 0 {
		return 0, false
	}

	return id, true
}

// Date formats of a tg://time link, as FormattedDate's DateFlags.
const (
	dateRelative = 1 << iota
	dateShortTime
	dateLongTime
	dateShortDate
	dateLongDate
	dateDayOfWeek
)

type formattedDate struct {
	date  int
	flags int
}

// linkFormattedDate returns the date and format of a tg://time?unix=&format= link.
func linkFormattedDate(url string) (formattedDate, bool) {
	var result formattedDate

	query, ok := tgLinkQuery(url, "time")
	if !ok {
		return result, false
	}

	format := ""

	for parameter := range strings.SplitSeq(query, "&") {
		key, value, _ := strings.Cut(parameter, "=")

		switch key {
		case "unix":
			date, valid := toIntegerSafe(value, 32)
			if !valid || date <= 0 {
				return result, false
			}

			result.date = int(date)
		case "format":
			format = value
		}
	}

	if result.date == 0 {
		return result, false
	}

	result.flags, ok = dateFlags(format)

	return result, ok
}

func dateFlags(format string) (int, bool) {
	if format == "r" || format == "R" {
		return dateRelative, true
	}

	flags := 0

	for i := range len(format) {
		switch format[i] {
		case 't':
			flags |= dateShortTime
		case 'T':
			flags |= dateLongTime
		case 'd':
			flags |= dateShortDate
		case 'D':
			flags |= dateLongDate
		case 'w', 'W':
			flags |= dateDayOfWeek
		default:
			return 0, false
		}
	}

	return flags, true
}

// tgLinkQuery returns the parameters of a tg://<host>?<parameters> link, as
// LinkManager::check_tg_url_host: the scheme and host match without case.
func tgLinkQuery(url, host string) (string, bool) {
	if !hasPrefixFold(url, "tg:") {
		return "", false
	}

	url = strings.TrimPrefix(url[len("tg:"):], "//")

	if !hasPrefixFold(url, host) || (len(url) > len(host) && strings.IndexByte("/?#", url[len(host)]) < 0) {
		return "", false
	}

	url = strings.TrimPrefix(url[len(host):], "/")

	query, ok := strings.CutPrefix(url, "?")
	if !ok {
		return "", false
	}

	query, _, _ = strings.Cut(query, "#")

	return query, true
}

// queryValue returns the value of the first parameter named key.
func queryValue(query, key string) (string, bool) {
	for parameter := range strings.SplitSeq(query, "&") {
		name, value, _ := strings.Cut(parameter, "=")
		if name == key {
			return value, true
		}
	}

	return "", false
}

// toIntegerSafe parses a number written in its normal form only, as TDLib's
// to_integer_safe: no sign but "-", no leading zeros.
func toIntegerSafe(s string, bits int) (int64, bool) {
	value, err := strconv.ParseInt(s, 10, bits)
	if err != nil || strconv.FormatInt(value, 10) != s {
		return 0, false
	}

	return value, true
}

func indexAnyOrLen(s, chars string) int {
	if i := strings.IndexAny(s, chars); i >= 0 {
		return i
	}

	return len(s)
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && asciiLower(s[:len(prefix)]) == prefix
}

// asciiLower lowers ASCII letters only, as TDLib's to_lower.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}

	return string(b)
}

// byteAt returns s[i], or 0 past the end, as reading a C++ string past its end gives '\0'.
func byteAt[T string | []byte](s T, i int) byte {
	if i < 0 || i >= len(s) {
		return 0
	}

	return s[i]
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == 0 || c == '\v'
}

func isDigit(c byte) bool {
	return '0' <= c && c <= '9'
}

func isAlnum(c byte) bool {
	lower := c | 0x20

	return isDigit(c) || ('a' <= lower && lower <= 'z')
}

func isHexDigit(c byte) bool {
	lower := c | 0x20

	return isDigit(c) || ('a' <= lower && lower <= 'f')
}
