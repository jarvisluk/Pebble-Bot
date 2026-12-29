package harness

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
)

type ImageDeliveryMode string

const ImageDeliveryNone, ImageDeliveryInlineBase64, ImageDeliveryLocalPath, ImageDeliveryFileURI ImageDeliveryMode = "none", "inline_base64", "local_path", "file_uri"
const defaultMaxInlineImageBytes, defaultMaxImageDimension, defaultMaxImagesPerTurn, defaultMaxNativeDocumentBytes = 4 << 20, 2048, 20, 10 << 20

type MediaCapabilities struct {
	ImageDelivery          ImageDeliveryMode `json:"imageDelivery"`
	MaxInlineImageBytes    int64             `json:"maxInlineImageBytes,omitempty"`
	MaxImageDimension      int               `json:"maxImageDimension,omitempty"`
	MaxImagesPerTurn       int               `json:"maxImagesPerTurn,omitempty"`
	NativeDocumentMIMEs    []string          `json:"nativeDocumentMimes,omitempty"`
	MaxNativeDocumentBytes int64             `json:"maxNativeDocumentBytes,omitempty"`
}

func baseMIMEType(mimeType string) string {
	base, _, _ := strings.Cut(mimeType, ";")
	return strings.TrimSpace(base)
}

func (c MediaCapabilities) SupportsNativeDocument(mimeType string) bool {
	base := baseMIMEType(mimeType)
	for _, allowed := range c.NativeDocumentMIMEs {
		if strings.EqualFold(strings.TrimSpace(allowed), base) {
			return true
		}
	}
	return false
}
func (c MediaCapabilities) effectiveMaxInlineBytes() int64 {
	if c.MaxInlineImageBytes > 0 {
		return c.MaxInlineImageBytes
	}
	return defaultMaxInlineImageBytes
}
func (c MediaCapabilities) effectiveMaxDimension() int {
	if c.MaxImageDimension > 0 {
		return c.MaxImageDimension
	}
	return defaultMaxImageDimension
}
func (c MediaCapabilities) effectiveMaxImages() int {
	if c.MaxImagesPerTurn > 0 {
		return c.MaxImagesPerTurn
	}
	return defaultMaxImagesPerTurn
}
func (c MediaCapabilities) effectiveMaxNativeDocBytes() int64 {
	if c.MaxNativeDocumentBytes > 0 {
		return c.MaxNativeDocumentBytes
	}
	return defaultMaxNativeDocumentBytes
}

type MediaCapabilityReporter interface {
	MediaCapabilities() MediaCapabilities
}

func MediaCapabilitiesOf(h Harness) MediaCapabilities {
	if h == nil {
		return MediaCapabilities{ImageDelivery: ImageDeliveryNone}
	}
	if r, ok := h.(MediaCapabilityReporter); ok {
		return r.MediaCapabilities()
	}
	return MediaCapabilities{ImageDelivery: ImageDeliveryNone}
}

type documentAttachment struct {
	Name, MimeType, DataB64 string
}

func formatAttachmentSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/float64(1<<10))
	case n > 0:
		return fmt.Sprintf("%d B", n)
	default:
		return ""
	}
}
const DefaultAttachmentOnlyPrompt = "Please check the attached file(s)."

func AppendAttachmentContextWithCaps(prompt string, atts []Attachment, caps MediaCapabilities) string {
	trimmed := strings.TrimSpace(prompt)
	if len(atts) == 0 {
		return prompt
	}
	trimmed = cmp.Or(trimmed, DefaultAttachmentOnlyPrompt)
	var lines []string
	imgCount := 0
	for i, a := range atts {
		p := a.WorkspacePath
		if p = cmp.Or(p, a.Path); p == "" && a.Name == "" {
			continue
		}
		name := strings.TrimSpace(a.Name)
		zzSet(name == "" && p != "", &name, filepath.Base(p))
		var metaParts []string
		if mt := strings.TrimSpace(a.MimeType); mt != "" {
			metaParts = append(metaParts, mt)
		}
		if a.Width > 0 && a.Height > 0 {
			metaParts = append(metaParts, fmt.Sprintf("%dx%d", a.Width, a.Height))
		}
		if sz := formatAttachmentSize(a.Size); sz != "" {
			metaParts = append(metaParts, sz)
		}
		if sum := strings.TrimSpace(a.Summary); sum != "" {
			metaParts = append(metaParts, sum)
		}
		if a.Kind == "image" {
			imgCount++
			if caps.ImageDelivery != "" && caps.ImageDelivery != ImageDeliveryNone && imgCount <= caps.effectiveMaxImages() {
				metaParts = append(metaParts, "image preview attached")
			}
		} else if caps.SupportsNativeDocument(a.MimeType) && a.Size > 0 && a.Size <= caps.effectiveMaxNativeDocBytes() {
			metaParts = append(metaParts, "native document attached")
		}
		if p != "" {
			metaParts = append(metaParts, "path: "+p)
		}
		if len(metaParts) > 0 {
			lines = append(lines, fmt.Sprintf("- #%d %s (%s)", i+1, name, strings.Join(metaParts, ", ")))
		} else {
			lines = append(lines, fmt.Sprintf("- #%d %s", i+1, name))
		}
	}
	if len(lines) == 0 {
		return trimmed
	}
	return fmt.Sprintf("%s\n\n[Attached files]\n%s", trimmed, strings.Join(lines, "\n"))
}
func readImageAttachmentsWithCaps(atts []Attachment, caps MediaCapabilities) []imageAttachment {
	if caps.ImageDelivery == ImageDeliveryNone {
		return nil
	}
	maxImages, maxDim, maxBytes := caps.effectiveMaxImages(), caps.effectiveMaxDimension(), caps.effectiveMaxInlineBytes()
	var out []imageAttachment
	for _, att := range atts {
		if att.Kind != "image" || att.Path == "" {
			continue
		}
		if len(out) >= maxImages {
			break
		}
		raw, mimeType, err := PrepareImageBytesForModel(att.Path, att.MimeType, maxDim, maxBytes)
		if err != nil || len(raw) == 0 {
			continue
		}
		out = append(out, imageAttachment{MimeType: mimeType, DataB64: base64.StdEncoding.EncodeToString(raw)})
	}
	return out
}
func readNativeDocumentAttachments(atts []Attachment, caps MediaCapabilities) []documentAttachment {
	if len(caps.NativeDocumentMIMEs) == 0 {
		return nil
	}
	maxBytes := caps.effectiveMaxNativeDocBytes()
	var out []documentAttachment
	for _, att := range atts {
		if att.Path == "" || !caps.SupportsNativeDocument(att.MimeType) {
			continue
		}
		info, err := os.Stat(att.Path)
		if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > maxBytes {
			continue
		}
		raw, err := os.ReadFile(att.Path)
		if err != nil || len(raw) == 0 || int64(len(raw)) > maxBytes {
			continue
		}
		baseMIME := strings.ToLower(baseMIMEType(att.MimeType))
		out = append(out, documentAttachment{Name: att.Name, MimeType: baseMIME, DataB64: base64.StdEncoding.EncodeToString(raw)})
	}
	return out
}
func prepareLocalImagePath(att Attachment, caps MediaCapabilities) string {
	if att.Path == "" {
		return ""
	}
	maxDim, maxBytes := caps.effectiveMaxDimension(), caps.effectiveMaxInlineBytes()
	needsDerive, origRaw, err := imageNeedsDerivative(att.Path, att.MimeType, maxDim, maxBytes)
	if err != nil || !needsDerive {
		return att.Path
	}
	derived, derivedMIME, err := deriveImageBytes(origRaw, att.MimeType, maxDim, maxBytes)
	if err != nil || len(derived) == 0 {
		return att.Path
	}
	ext, sum, cacheDir := zzPick(derivedMIME == "image/png", ".png", ".jpg"), sha256.Sum256(origRaw), filepath.Join(os.TempDir(), "pebble-model-img-cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return att.Path
	}
	cachePath := filepath.Join(cacheDir, fmt.Sprintf("%s_d%d_b%d%s", hex.EncodeToString(sum[:12]), maxDim, maxBytes, ext))
	if _, statErr := os.Stat(cachePath); statErr == nil {
		return cachePath
	}
	if err := writeFileIfChanged(cachePath, derived, 0o600); err != nil {
		return att.Path
	}
	return cachePath
}
func PrepareImageBytesForModel(path, mimeType string, maxDim int, maxBytes int64) ([]byte, string, error) {
	needsDerive, origRaw, err := imageNeedsDerivative(path, mimeType, maxDim, maxBytes)
	if err != nil {
		return nil, "", err
	}
	mt := normalizeImageMIME(mimeType, origRaw)
	if !needsDerive {
		return origRaw, mt, nil
	}
	derived, derivedMIME, derr := deriveImageBytes(origRaw, mt, maxDim, maxBytes)
	if derr != nil || len(derived) == 0 {
		if maxBytes > 0 && int64(len(origRaw)) > maxBytes {
			return nil, "", fmt.Errorf("image exceeds max inline size (%d bytes)", maxBytes)
		}
		return origRaw, mt, nil
	}
	return derived, derivedMIME, nil
}
func normalizeImageMIME(mimeType string, raw []byte) string {
	base := strings.ToLower(baseMIMEType(mimeType))
	switch base {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return base
	}
	if len(raw) >= 8 && bytes.Equal(raw[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "image/png"
	}
	if len(raw) >= 3 && raw[0] == 0xff && raw[1] == 0xd8 && raw[2] == 0xff {
		return "image/jpeg"
	}
	return zzPick(len(raw) >= 6 && (string(raw[:6]) == "GIF87a" || string(raw[:6]) == "GIF89a"), "image/gif", "image/png")
}
func jpegHasEXIF(raw []byte) bool {
	if len(raw) < 4 || raw[0] != 0xff || raw[1] != 0xd8 {
		return false
	}
	i := 2
	for i+4 <= len(raw) {
		if raw[i] != 0xff {
			return false
		}
		marker := raw[i+1]
		if marker == 0xda || marker == 0xd9 {
			return false
		}
		if marker == 0xe1 {
			return true
		}
		segLen := int(raw[i+2])<<8 | int(raw[i+3])
		if segLen < 2 {
			return false
		}
		i += 2 + segLen
	}
	return false
}
func imageNeedsDerivative(path, mimeType string, maxDim int, maxBytes int64) (bool, []byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, nil, err
	}
	if len(raw) == 0 {
		return false, nil, os.ErrInvalid
	}
	mt := normalizeImageMIME(mimeType, raw)
	if mt == "image/webp" {
		return false, raw, nil
	}
	if maxBytes > 0 && int64(len(raw)) > maxBytes || mt == "image/jpeg" && jpegHasEXIF(raw) {
		return true, raw, nil
	}
	if maxDim > 0 {
		if cfg, _, cerr := image.DecodeConfig(bytes.NewReader(raw)); cerr == nil {
			if cfg.Width > maxDim || cfg.Height > maxDim {
				return true, raw, nil
			}
		}
	}
	return false, raw, nil
}
func decodeStandardImage(raw []byte, mimeType string) (image.Image, error) {
	switch mimeType {
	case "image/png":
		return png.Decode(bytes.NewReader(raw))
	case "image/jpeg":
		return jpeg.Decode(bytes.NewReader(raw))
	case "image/gif":
		return gif.Decode(bytes.NewReader(raw))
	default:
		img, _, err := image.Decode(bytes.NewReader(raw))
		return img, err
	}
}
func hasTransparency(img image.Image) bool {
	b := img.Bounds()
	stepX, stepY := max(1, b.Dx()/64), max(1, b.Dy()/64)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			if _, _, _, a := img.At(x, y).RGBA(); a < 0xffff {
				return true
			}
		}
	}
	return false
}
func resizeBilinear(src image.Image, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	zzSet(dstW <= 0, &dstW, 1)
	zzSet(dstH <= 0, &dstH, 1)
	dst, xRatio, yRatio := image.NewRGBA(image.Rect(0, 0, dstW, dstH)), float64(sw)/float64(dstW), float64(sh)/float64(dstH)
	if rgba, ok := src.(*image.RGBA); ok {
		sp, dp, sStride, dStride := rgba.Pix, dst.Pix, rgba.Stride, dst.Stride
		for y := 0; y < dstH; y++ {
			sy := max((float64(y)+0.5)*yRatio-0.5, 0)
			y0 := int(sy)
			y1, fy := min(y0+1, sh-1), sy-float64(y0)
			row0, row1, dRow := y0*sStride, y1*sStride, y*dStride
			ify := 1 - fy
			for x := 0; x < dstW; x++ {
				sx := max((float64(x)+0.5)*xRatio-0.5, 0)
				x0 := int(sx)
				x1, fx := min(x0+1, sw-1), sx-float64(x0)
				ifx := 1 - fx
				w00, w10, w01, w11 := ifx*ify, fx*ify, ifx*fy, fx*fy
				i00, i10, i01, i11 := row0+x0*4, row0+x1*4, row1+x0*4, row1+x1*4
				di := dRow + x*4
				dp[di+0] = uint8(float64(sp[i00+0])*w00 + float64(sp[i10+0])*w10 + float64(sp[i01+0])*w01 + float64(sp[i11+0])*w11 + 0.5)
				dp[di+1] = uint8(float64(sp[i00+1])*w00 + float64(sp[i10+1])*w10 + float64(sp[i01+1])*w01 + float64(sp[i11+1])*w11 + 0.5)
				dp[di+2] = uint8(float64(sp[i00+2])*w00 + float64(sp[i10+2])*w10 + float64(sp[i01+2])*w01 + float64(sp[i11+2])*w11 + 0.5)
				dp[di+3] = uint8(float64(sp[i00+3])*w00 + float64(sp[i10+3])*w10 + float64(sp[i01+3])*w01 + float64(sp[i11+3])*w11 + 0.5)
			}
		}
		return dst
	}
	if ycc, ok := src.(*image.YCbCr); ok {
		dp, dStride := dst.Pix, dst.Stride
		for y := 0; y < dstH; y++ {
			sy := max((float64(y)+0.5)*yRatio-0.5, 0)
			y0 := int(sy)
			y1, fy := min(y0+1, sh-1), sy-float64(y0)
			dRow, ify := y*dStride, 1-fy
			for x := 0; x < dstW; x++ {
				sx := max((float64(x)+0.5)*xRatio-0.5, 0)
				x0 := int(sx)
				x1, fx := min(x0+1, sw-1), sx-float64(x0)
				ifx := 1 - fx
				w00, w10, w01, w11 := ifx*ify, fx*ify, ifx*fy, fx*fy
				px0, px1, py0, py1 := sb.Min.X+x0, sb.Min.X+x1, sb.Min.Y+y0, sb.Min.Y+y1
				yi00, ci00 := ycc.YOffset(px0, py0), ycc.COffset(px0, py0)
				yi10, ci10 := ycc.YOffset(px1, py0), ycc.COffset(px1, py0)
				yi01, ci01 := ycc.YOffset(px0, py1), ycc.COffset(px0, py1)
				yi11, ci11 := ycc.YOffset(px1, py1), ycc.COffset(px1, py1)
				r00, g00, b00 := color.YCbCrToRGB(ycc.Y[yi00], ycc.Cb[ci00], ycc.Cr[ci00])
				r10, g10, b10 := color.YCbCrToRGB(ycc.Y[yi10], ycc.Cb[ci10], ycc.Cr[ci10])
				r01, g01, b01 := color.YCbCrToRGB(ycc.Y[yi01], ycc.Cb[ci01], ycc.Cr[ci01])
				r11, g11, b11 := color.YCbCrToRGB(ycc.Y[yi11], ycc.Cb[ci11], ycc.Cr[ci11])
				di := dRow + x*4
				dp[di+0] = uint8(float64(r00)*w00 + float64(r10)*w10 + float64(r01)*w01 + float64(r11)*w11 + 0.5)
				dp[di+1] = uint8(float64(g00)*w00 + float64(g10)*w10 + float64(g01)*w01 + float64(g11)*w11 + 0.5)
				dp[di+2] = uint8(float64(b00)*w00 + float64(b10)*w10 + float64(b01)*w01 + float64(b11)*w11 + 0.5)
				dp[di+3] = 255
			}
		}
		return dst
	}
	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*yRatio - 0.5
		sy = max(sy, 0)
		y0 := int(math.Floor(sy))
		y1, fy := min(y0+1, sh-1), sy-float64(y0)
		for x := 0; x < dstW; x++ {
			sx := (float64(x)+0.5)*xRatio - 0.5
			sx = max(sx, 0)
			x0 := int(math.Floor(sx))
			x1, fx := min(x0+1, sw-1), sx-float64(x0)
			r00, g00, b00, a00 := src.At(sb.Min.X+x0, sb.Min.Y+y0).RGBA()
			r10, g10, b10, a10 := src.At(sb.Min.X+x1, sb.Min.Y+y0).RGBA()
			r01, g01, b01, a01 := src.At(sb.Min.X+x0, sb.Min.Y+y1).RGBA()
			r11, g11, b11, a11 := src.At(sb.Min.X+x1, sb.Min.Y+y1).RGBA()
			blend := func(c00, c10, c01, c11 uint32) uint8 {
				top, bot := float64(c00)*(1-fx)+float64(c10)*fx, float64(c01)*(1-fx)+float64(c11)*fx
				v := (top*(1-fy) + bot*fy) / 257.0
				if v < 0 {
					return 0
				}
				if v > 255 {
					return 255
				}
				return uint8(math.Round(v))
			}
			dst.SetRGBA(x, y, color.RGBA{R: blend(r00, r10, r01, r11), G: blend(g00, g10, g01, g11), B: blend(b00, b10, b01, b11), A: blend(a00, a10, a01, a11)})
		}
	}
	return dst
}
func deriveImageBytes(raw []byte, mimeType string, maxDim int, maxBytes int64) ([]byte, string, error) {
	img, err := decodeStandardImage(raw, mimeType)
	if err != nil {
		return nil, "", err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, "", os.ErrInvalid
	}
	curImg := img
	if maxDim > 0 && (w > maxDim || h > maxDim) {
		scale := float64(maxDim) / float64(max(w, h))
		nw, nh := max(1, int(math.Round(float64(w)*scale))), max(1, int(math.Round(float64(h)*scale)))
		curImg = resizeBilinear(img, nw, nh)
		w, h = nw, nh
	}
	if transparent := mimeType == "image/png" && hasTransparency(curImg); transparent {
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&buf, curImg); err == nil {
			if maxBytes <= 0 || int64(buf.Len()) <= maxBytes {
				return buf.Bytes(), "image/png", nil
			}
		}
	}
	qualities := []int{86, 76, 65}
	for attempt := 0; attempt < 3; attempt++ {
		for _, q := range qualities {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, curImg, &jpeg.Options{Quality: q}); err != nil {
				return nil, "", err
			}
			if maxBytes <= 0 || int64(buf.Len()) <= maxBytes {
				return buf.Bytes(), "image/jpeg", nil
			}
		}
		if w <= 320 || h <= 320 {
			break
		}
		w, h = max(1, int(math.Round(float64(w)*0.75))), max(1, int(math.Round(float64(h)*0.75)))
		curImg = resizeBilinear(curImg, w, h)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, curImg, &jpeg.Options{Quality: 60}); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "image/jpeg", nil
}
func RenderThumbnailJPEG(path, mimeType string, maxDim int) ([]byte, string, error) {
	maxDim = max(maxDim, 64)
	maxDim = min(maxDim, 1024)
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	mt := normalizeImageMIME(mimeType, raw)
	if mt == "image/webp" {
		return raw, mt, nil
	}
	img, err := decodeStandardImage(raw, mt)
	if err != nil {
		return nil, "", err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, "", os.ErrInvalid
	}
	outImg := img
	if w > maxDim || h > maxDim {
		scale := float64(maxDim) / float64(max(w, h))
		nw, nh := max(1, int(math.Round(float64(w)*scale))), max(1, int(math.Round(float64(h)*scale)))
		outImg = resizeBilinear(img, nw, nh)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, outImg, &jpeg.Options{Quality: 80}); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "image/jpeg", nil
}
