package psn

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// FirmwareEntry describes a single firmware PUP available from Sony's CDN.
type FirmwareEntry struct {
	Region  string `json:"region"`
	Type    string `json:"type,omitempty"`
	Version string `json:"version"`
	URL     string `json:"url"`
	Size    int64  `json:"size,omitempty"`
	SHA1Sum string `json:"sha1sum,omitempty"`
}

// FirmwareList is the merged, deduplicated result of a firmware lookup across
// all regions for one console.
type FirmwareList struct {
	Console string          `json:"console"` // "ps3" | "ps4" | "ps5" | "ps_vita"
	Entries []FirmwareEntry `json:"entries"`
}

// firmwareRegions is the set of region codes Sony supports for firmware
// distribution.
var firmwareRegions = []string{"us", "eu", "jp", "kr", "uk", "mx", "au", "sa", "tw", "ru", "cn", "br"}

const ps3FirmwareEndpoint = "https://f%s01.ps3.update.playstation.net/update/ps3/list/%s/ps3-updatelist.txt"

// LookupPS3Firmware fetches PS3 firmware listings from all regions.
func (c *Client) LookupPS3Firmware(ctx context.Context) (*FirmwareList, error) {
	list := &FirmwareList{Console: "ps3"}
	c.activity.Infof("psn", "PS3 firmware: fanning out across %d regions", len(firmwareRegions))

	results := c.fetchFirmwareRegions(ctx, "PS3", func(region string) ([]FirmwareEntry, error) {
		return c.fetchPS3FirmwareTXT(ctx, fmt.Sprintf(ps3FirmwareEndpoint, region, region), region)
	})
	if err := firmwareRegionsError(ctx, results); err != nil {
		return nil, err
	}
	for _, result := range results {
		if result.err != nil {
			c.activity.Warnf("psn", "PS3 firmware %s: unreachable (%v)", result.region, result.err)
			continue
		}
		c.activity.Infof("psn", "PS3 firmware %s: %d entr%s", result.region, len(result.entries), pluralY(len(result.entries)))
		list.Entries = append(list.Entries, result.entries...)
	}
	sortFirmwareEntries(list.Entries)

	c.activity.Infof("psn", "PS3 firmware: %d downloadable entr%s", len(list.Entries), pluralY(len(list.Entries)))
	return list, nil
}

func (c *Client) fetchPS3FirmwareTXT(ctx context.Context, url, region string) ([]FirmwareEntry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	entries, err := parsePS3FirmwareTXT(body, region)
	if err != nil {
		return nil, err
	}
	c.fillFirmwareSizes(ctx, entries)
	return entries, nil
}

// parsePS3FirmwareTXT parses ps3-updatelist.txt, lines of semicolon-separated
// key=value tokens. It publishes no SHA-1 or size.
func parsePS3FirmwareTXT(body []byte, region string) ([]FirmwareEntry, error) {
	var entries []FirmwareEntry

	scanner := bufio.NewScanner(bytes.NewReader(body))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		tokens := strings.Split(line, ";")

		var ver, dlURL string
		for _, tok := range tokens {
			tok = strings.TrimSpace(tok)
			if strings.HasPrefix(tok, "CompatibleSystemSoftwareVersion=") {
				ver = strings.TrimPrefix(tok, "CompatibleSystemSoftwareVersion=")
				ver = normalisePS3Version(ver)
			}
			if strings.HasPrefix(tok, "SystemSoftwareVersion=") {
				ver = strings.TrimPrefix(tok, "SystemSoftwareVersion=")
				ver = normalisePS3Version(ver)
			}
			if strings.HasPrefix(tok, "SystemSoftwarePackageUrl=") {
				dlURL = strings.TrimPrefix(tok, "SystemSoftwarePackageUrl=")
			}
			if strings.HasPrefix(tok, "CDN=") {
				url := strings.TrimPrefix(tok, "CDN=")
				if strings.Contains(url, "PS3UPDAT.PUP") {
					dlURL = url
				}
			}
		}

		if ver == "" || dlURL == "" {
			continue
		}
		entries = append(entries, FirmwareEntry{
			Region:  region,
			Type:    "Firmware",
			Version: ver,
			URL:     dlURL,
		})
	}

	return entries, scanner.Err()
}

var ps3FirmwareToken = regexp.MustCompile(`^([0-9]{2})([0-9]{2})$`)
var ps3FirmwareDotted = regexp.MustCompile(`^(?:0\.)?([0-9]{1,2})\.([0-9]{2})(?:00)?$`)

func normalisePS3Version(raw string) string {
	raw = strings.TrimSuffix(strings.TrimSpace(raw), "-")
	match := ps3FirmwareDotted.FindStringSubmatch(raw)
	if match == nil {
		match = ps3FirmwareToken.FindStringSubmatch(raw)
	}
	if match == nil {
		return raw
	}
	major := strings.TrimLeft(match[1], "0")
	if major == "" {
		major = "0"
	}
	return major + "." + match[2]
}

var dottedFirmwareRelease = regexp.MustCompile(`^([0-9]{1,2})\.([0-9]{2})$`)

// PS4 and Vita encode the release digits in the upper two bytes.
func normalisePackedFirmwareVersion(raw string) string {
	raw = strings.TrimSpace(raw)
	if match := dottedFirmwareRelease.FindStringSubmatch(raw); match != nil {
		major, _ := strconv.Atoi(match[1])
		return fmt.Sprintf("%d.%s", major, match[2])
	}
	packed, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || packed == 0 || packed&0xffff != 0 {
		return raw
	}
	major, minor := packed>>24, (packed>>16)&0xff
	if major>>4 > 9 || major&0xf > 9 || minor>>4 > 9 || minor&0xf > 9 {
		return raw
	}
	return fmt.Sprintf("%x.%02x", major, minor)
}

const ps4FirmwareEndpoint = "https://f%s01.ps4.update.playstation.net/update/ps4/list/%s/ps4-updatelist.xml"

// LookupPS4Firmware fetches PS4 firmware listings from all regions.
func (c *Client) LookupPS4Firmware(ctx context.Context) (*FirmwareList, error) {
	return c.lookupXMLFirmware(ctx, "ps4", ps4FirmwareEndpoint, "")
}

// LookupPS5Firmware fetches PS5 firmware listings from all regions. The PS5
// endpoint embeds an obfuscation token.
func (c *Client) LookupPS5Firmware(ctx context.Context) (*FirmwareList, error) {
	return c.lookupXMLFirmware(ctx, "ps5", ps5FirmwareEndpoint, ps5FirmwareToken)
}

// LookupVitaFirmware fetches PSVita firmware listings from all regions.
func (c *Client) LookupVitaFirmware(ctx context.Context) (*FirmwareList, error) {
	return c.lookupXMLFirmware(ctx, "ps_vita", vitaFirmwareEndpoint, "")
}

// lookupXMLFirmware is the shared PS4/PS5/Vita fan-out. token is empty except
// for PS5.
func (c *Client) lookupXMLFirmware(ctx context.Context, console, endpoint, token string) (*FirmwareList, error) {
	list := &FirmwareList{Console: console}
	c.activity.Infof("psn", "%s firmware: fanning out across %d regions", console, len(firmwareRegions))

	results := c.fetchFirmwareRegions(ctx, console, func(region string) ([]FirmwareEntry, error) {
		var url string
		if token != "" {
			url = fmt.Sprintf(endpoint, region, token, region)
		} else {
			url = fmt.Sprintf(endpoint, region, region)
		}
		return c.fetchFirmwareXML(ctx, url, region, console)
	})
	if err := firmwareRegionsError(ctx, results); err != nil {
		return nil, err
	}
	for _, result := range results {
		if result.err != nil {
			c.activity.Warnf("psn", "%s firmware %s: unreachable (%v)", console, result.region, result.err)
			continue
		}
		c.activity.Infof("psn", "%s firmware %s: %d entr%s", console, result.region, len(result.entries), pluralY(len(result.entries)))
		list.Entries = append(list.Entries, result.entries...)
	}
	sortFirmwareEntries(list.Entries)

	c.activity.Infof("psn", "%s firmware: %d downloadable entr%s", console, len(list.Entries), pluralY(len(list.Entries)))
	return list, nil
}

type firmwareRegionResult struct {
	index   int
	region  string
	entries []FirmwareEntry
	err     error
}

func (c *Client) fetchFirmwareRegions(ctx context.Context, console string, fetch func(region string) ([]FirmwareEntry, error)) []firmwareRegionResult {
	results := make([]firmwareRegionResult, len(firmwareRegions))
	var wg sync.WaitGroup
	for i, region := range firmwareRegions {
		i, region := i, region
		results[i] = firmwareRegionResult{index: i, region: region}
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.activity.Infof("psn", "%s firmware %s: fetching", console, region)
			entries, err := fetch(region)
			results[i] = firmwareRegionResult{
				index:   i,
				region:  region,
				entries: entries,
				err:     err,
			}
		}()
	}
	wg.Wait()
	sort.Slice(results, func(i, j int) bool { return results[i].index < results[j].index })
	return results
}

func sortFirmwareEntries(entries []FirmwareEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Region != entries[j].Region {
			return entries[i].Region < entries[j].Region
		}
		if entries[i].Type != entries[j].Type {
			return entries[i].Type < entries[j].Type
		}
		return entries[i].Version > entries[j].Version
	})
}

// pluralY returns the ending of "entry/entries" for n.
func pluralY(n int) string {
	if n == 1 {
		return "y"
	}
	return "ies"
}

const ps5FirmwareEndpoint = "http://f%s01.ps5.update.playstation.net/update/ps5/official/%s/list/%s/updatelist.xml"

const vitaFirmwareEndpoint = "https://f%s01.psp2.update.playstation.net/update/psp2/list/%s/psp2-updatelist.xml"

// fwUpdateDataList is the root of PS4, PS5 and PSVita firmware XML. PS4/PS5
// put images under <system_pup> and <recovery_pup>; Vita uses <version> and
// <recovery spkg_type="systemdata|preinst">.
type fwUpdateDataList struct {
	XMLName xml.Name   `xml:"update_data_list"`
	Regions []fwRegion `xml:"region"`
}

type fwRegion struct {
	ID           string          `xml:"id,attr"`
	SystemPUPs   []fwSystemPUP   `xml:"system_pup"`
	RecoveryPUPs []fwRecoveryPUP `xml:"recovery_pup"`
	Versions     []fwVersionNode `xml:"version"`
	Recoveries   []fwRecovery    `xml:"recovery"`
}

type fwUpdateData struct {
	UpdateType string  `xml:"update_type,attr"`
	Image      fwImage `xml:"image"`
}

type fwImage struct {
	Version string `xml:"spkg_version,attr"`
	Size    int64  `xml:"size,attr"`
	URL     string `xml:",chardata"`
}

type fwSystemPUP struct {
	Label             string         `xml:"label,attr"`
	AutoUpdateVersion string         `xml:"auto_update_version,attr"`
	Updates           []fwUpdateData `xml:"update_data"`
}

type fwRecoveryPUP struct {
	Type      string      `xml:"type,attr"`
	SystemPUP fwSystemPUP `xml:"system_pup"`
	Image     fwImage     `xml:"image"`
}

type fwVersionNode struct {
	Label   string         `xml:"label,attr"`
	Updates []fwUpdateData `xml:"update_data"`
}

type fwRecovery struct {
	SPKGType string  `xml:"spkg_type,attr"`
	Image    fwImage `xml:"image"`
}

func (c *Client) fetchFirmwareXML(ctx context.Context, url, region, console string) ([]FirmwareEntry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	entries, err := parseFirmwareXML(body, region)
	if err != nil {
		return nil, err
	}
	c.fillFirmwareSizes(ctx, entries)
	return entries, nil
}

func (c *Client) fillFirmwareSizes(ctx context.Context, entries []FirmwareEntry) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i := range entries {
		if entries[i].Size > 0 || entries[i].URL == "" {
			continue
		}
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if size := c.contentLength(ctx, entries[i].URL); size > 0 {
				entries[i].Size = size
			}
		}()
	}
	wg.Wait()
}

func (c *Client) contentLength(ctx context.Context, url string) int64 {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return 0
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return 0
	}
	return resp.ContentLength
}

// parseFirmwareXML parses a PS4/PS5/PSVita firmware XML document.
func parseFirmwareXML(body []byte, region string) ([]FirmwareEntry, error) {
	if len(body) == 0 {
		return nil, nil
	}

	var list fwUpdateDataList
	if err := xml.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("parse firmware xml: %w", err)
	}

	var entries []FirmwareEntry
	for _, xmlRegion := range list.Regions {
		entryRegion := region
		if xmlRegion.ID != "" {
			entryRegion = xmlRegion.ID
		}

		for _, pup := range xmlRegion.SystemPUPs {
			ver := firmwareVersionLabel(pup)
			for _, upd := range pup.Updates {
				if e, ok := firmwareEntry(entryRegion, firmwareType(upd.UpdateType), ver, upd.Image); ok {
					entries = append(entries, e)
				}
			}
		}

		for _, recovery := range xmlRegion.RecoveryPUPs {
			if e, ok := firmwareEntry(entryRegion, firmwareType(recovery.Type), firmwareVersionLabel(recovery.SystemPUP), recovery.Image); ok {
				entries = append(entries, e)
			}
		}

		for _, version := range xmlRegion.Versions {
			ver := strings.TrimSpace(version.Label)
			for _, upd := range version.Updates {
				if e, ok := firmwareEntry(entryRegion, firmwareType(upd.UpdateType), ver, upd.Image); ok {
					entries = append(entries, e)
				}
			}
		}

		for _, recovery := range xmlRegion.Recoveries {
			if e, ok := firmwareEntry(entryRegion, firmwareType(recovery.SPKGType), "", recovery.Image); ok {
				entries = append(entries, e)
			}
		}
	}

	return entries, nil
}

func firmwareEntry(region, typ, version string, image fwImage) (FirmwareEntry, bool) {
	rawURL := strings.TrimSpace(image.URL)
	if rawURL == "" {
		return FirmwareEntry{}, false
	}
	if typ == "" {
		typ = "Firmware"
	}
	if version == "" {
		version = strings.TrimSpace(image.Version)
	}
	if version == "" {
		version = imageVersionFallback(rawURL)
	}
	return FirmwareEntry{
		Region:  region,
		Type:    typ,
		Version: version,
		URL:     rawURL,
		Size:    image.Size,
	}, true
}

func firmwareVersionLabel(pup fwSystemPUP) string {
	label := strings.TrimSpace(pup.Label)
	if label == "" {
		return ""
	}
	// PS5 labels are long build strings, shown as their release token, e.g.
	// 26.04-13.40.00.02-... -> 26.04-13.40.00.
	parts := strings.Split(label, "-")
	if len(parts) >= 2 && strings.Count(parts[1], ".") >= 2 {
		v := strings.Split(parts[1], ".")
		nn := "00"
		if pup.AutoUpdateVersion != "" && pup.AutoUpdateVersion != "00.00" {
			nn = "01"
		}
		return fmt.Sprintf("%s-%s.%s.%s", parts[0], v[0], v[1], nn)
	}
	return label
}

func firmwareType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "full", "system":
		return "Firmware"
	case "default", "recovery":
		return "Recovery"
	case "systemdata":
		return "Fonts"
	case "preinst":
		return "Preinst"
	default:
		return raw
	}
}

func imageVersionFallback(rawURL string) string {
	parts := strings.Split(rawURL, "/")
	if len(parts) >= 2 {
		return strings.TrimSpace(parts[len(parts)-2])
	}
	return ""
}

func firmwareRegionsError(ctx context.Context, results []firmwareRegionResult) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, result := range results {
		if result.err == nil {
			return nil
		}
	}
	if len(results) > 0 {
		return fmt.Errorf("could not load firmware updates from any region: %w", results[0].err)
	}
	return fmt.Errorf("no firmware regions configured")
}
