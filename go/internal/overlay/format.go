// Package overlay implements the cold/hot market price split: a compact,
// token-free UEX snapshot (market_overlay.json.gz) that is transparently
// layered over the static knowledge DB at query time.
package overlay

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	// SchemaVersion is the wire contract version for manifest + overlay.
	SchemaVersion = 1
	// OverlayFileName is the local/remote data package name.
	OverlayFileName = "market_overlay.json.gz"
	// ManifestFileName is the remote manifest name.
	ManifestFileName = "manifest.json"
	// LocalManifestFileName caches the last accepted manifest next to the package.
	LocalManifestFileName = "market_overlay.manifest.json"
	// DefaultBaseURL is the public gh-pages overlay directory.
	DefaultBaseURL = "https://ngu-forever.github.io/archangel-mcp/overlay"

	maxOverlayBytes = 64 << 20
	maxQuoteRows    = 200000
)

// Manifest describes one published overlay package.
type Manifest struct {
	SchemaVersion int    `json:"schema_version"`
	GameVersion   string `json:"game_version"`
	GeneratedAt   string `json:"generated_at"`
	RowCount      int    `json:"row_count"`
	SHA256        string `json:"sha256"`
	URL           string `json:"url"`
}

// MarketOverlay is the compact, canonical-key-addressed UEX snapshot.
type MarketOverlay struct {
	SchemaVersion   int            `json:"schema_version"`
	Source          string         `json:"source"`
	GameVersion     string         `json:"game_version"`
	GeneratedAt     string         `json:"generated_at"`
	CommodityPrices []PriceQuote   `json:"commodity_prices"`
	ShipPurchases   []VehicleQuote `json:"ship_purchases"`
}

// PriceQuote is one commodity buy/sell quote at one terminal.
type PriceQuote struct {
	ItemKey     string  `json:"item_key"`
	TerminalKey string  `json:"terminal_key"`
	Side        string  `json:"side"`
	Price       float64 `json:"price"`
	SCU         float64 `json:"scu,omitempty"`
	ReportedAt  string  `json:"reported_at,omitempty"`
}

// VehicleQuote is one in-game ship purchase price at one terminal.
type VehicleQuote struct {
	ShipKey     string  `json:"ship_key"`
	TerminalKey string  `json:"terminal_key"`
	Price       float64 `json:"price"`
	ReportedAt  string  `json:"reported_at,omitempty"`
}

// RowCount counts every quote row carried by the overlay.
func (o *MarketOverlay) RowCount() int {
	if o == nil {
		return 0
	}
	return len(o.CommodityPrices) + len(o.ShipPurchases)
}

// Validate enforces the contract C invariants before a package is trusted.
func (o *MarketOverlay) Validate() error {
	if o == nil {
		return errors.New("overlay: empty package")
	}
	if o.SchemaVersion != SchemaVersion {
		return fmt.Errorf("overlay: unsupported schema_version %d (want %d)", o.SchemaVersion, SchemaVersion)
	}
	if strings.TrimSpace(o.GameVersion) == "" {
		return errors.New("overlay: game_version is required")
	}
	if _, err := time.Parse(time.RFC3339, strings.TrimSpace(o.GeneratedAt)); err != nil {
		return fmt.Errorf("overlay: generated_at must be RFC3339: %w", err)
	}
	if o.RowCount() > maxQuoteRows {
		return fmt.Errorf("overlay: too many rows (%d > %d)", o.RowCount(), maxQuoteRows)
	}
	for i, q := range o.CommodityPrices {
		if strings.TrimSpace(q.ItemKey) == "" || strings.TrimSpace(q.TerminalKey) == "" {
			return fmt.Errorf("overlay: commodity_prices[%d] missing canonical key", i)
		}
		if q.Side != "buy" && q.Side != "sell" {
			return fmt.Errorf("overlay: commodity_prices[%d] bad side %q", i, q.Side)
		}
		if q.Price <= 0 {
			return fmt.Errorf("overlay: commodity_prices[%d] non-positive price", i)
		}
	}
	for i, q := range o.ShipPurchases {
		if strings.TrimSpace(q.ShipKey) == "" || strings.TrimSpace(q.TerminalKey) == "" {
			return fmt.Errorf("overlay: ship_purchases[%d] missing canonical key", i)
		}
		if q.Price <= 0 {
			return fmt.Errorf("overlay: ship_purchases[%d] non-positive price", i)
		}
	}
	return nil
}

// Validate enforces the manifest invariants used by the updater.
func (m *Manifest) Validate() error {
	if m == nil {
		return errors.New("manifest: empty")
	}
	if m.SchemaVersion != SchemaVersion {
		return fmt.Errorf("manifest: unsupported schema_version %d (want %d)", m.SchemaVersion, SchemaVersion)
	}
	if strings.TrimSpace(m.GameVersion) == "" {
		return errors.New("manifest: game_version is required")
	}
	if _, err := time.Parse(time.RFC3339, strings.TrimSpace(m.GeneratedAt)); err != nil {
		return fmt.Errorf("manifest: generated_at must be RFC3339: %w", err)
	}
	if _, err := hex.DecodeString(strings.TrimSpace(m.SHA256)); err != nil || len(strings.TrimSpace(m.SHA256)) != 64 {
		return fmt.Errorf("manifest: sha256 must be 64 hex chars")
	}
	if strings.TrimSpace(m.URL) == "" {
		return errors.New("manifest: url is required")
	}
	if m.RowCount < 0 {
		return errors.New("manifest: negative row_count")
	}
	return nil
}

// SHA256Hex returns the lower-case hex SHA256 of data.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// MarshalOverlay serializes the overlay to gzip JSON and returns its SHA256.
// The digest is computed over the compressed bytes, matching manifest.sha256.
func MarshalOverlay(o *MarketOverlay) (data []byte, sha string, err error) {
	if err := o.Validate(); err != nil {
		return nil, "", err
	}
	raw, err := json.Marshal(o)
	if err != nil {
		return nil, "", fmt.Errorf("overlay marshal: %w", err)
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, "", err
	}
	if _, err := zw.Write(raw); err != nil {
		_ = zw.Close()
		return nil, "", err
	}
	if err := zw.Close(); err != nil {
		return nil, "", err
	}
	data = buf.Bytes()
	return data, SHA256Hex(data), nil
}

// UnmarshalOverlay decodes and validates a gzip JSON overlay package.
func UnmarshalOverlay(data []byte) (*MarketOverlay, error) {
	if len(data) == 0 {
		return nil, errors.New("overlay: empty payload")
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("overlay: bad gzip: %w", err)
	}
	defer zr.Close()
	raw, err := io.ReadAll(io.LimitReader(zr, maxOverlayBytes+1))
	if err != nil {
		return nil, fmt.Errorf("overlay: read gzip: %w", err)
	}
	if len(raw) > maxOverlayBytes {
		return nil, errors.New("overlay: payload exceeds size limit")
	}
	var out MarketOverlay
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("overlay: bad json: %w", err)
	}
	if err := out.Validate(); err != nil {
		return nil, err
	}
	return &out, nil
}

// DecodeManifest parses and validates manifest.json.
func DecodeManifest(data []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("manifest: bad json: %w", err)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}
