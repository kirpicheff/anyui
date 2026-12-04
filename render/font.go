package render

import (
	"image"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

const (
	defaultAlphaGlyphCacheCap    = 2048
	defaultColoredGlyphCacheCap  = 4096
	defaultColoredGlyphCacheByte = 8 << 20
)

// FontStyle задаёт начертание шрифта.
type FontStyle uint8

const (
	FontRegular FontStyle = iota
	FontBold
	FontMono
)

// TextShadowStyle задаёт параметры тени или мягкого свечения текста в физических пикселях.
type TextShadowStyle struct {
	OffsetX float32
	OffsetY float32
	Blur    float32
	Color   Color
}

// TextRenderOptions задаёт расширенные параметры измерения и отрисовки текста.
type TextRenderOptions struct {
	Style           FontStyle
	LetterSpacingPx float32
	Shadow          *TextShadowStyle
}

type glyphKey struct {
	r    rune
	size int
	subX uint8
}

type coloredGlyphKey struct {
	style FontStyle
	r     rune
	size  int
	subX  uint8
	color Color
}

type cachedGlyph struct {
	w, h     int
	offX     int
	offY     int
	advance  fixed.Int26_6
	alpha    []byte
	notEmpty bool
}

type coloredGlyph struct {
	w, h     int
	offX     int
	offY     int
	advance  fixed.Int26_6
	bgra     []byte
	notEmpty bool
}

type faceEntry struct {
	face       font.Face
	ascent     int // Смещение baseline от верхнего края строки с учётом half-leading
	capHeight  int // Высота заглавных букв/цифр над baseline
	lineHeight int
}

type fontSet struct {
	mu           sync.Mutex
	sfntFont     *sfnt.Font
	sfntBuf      sfnt.Buffer
	hasASCII     [128]uint8 // 0 — не проверено, 1 — отсутствует, 2 — присутствует
	hasRuneCache map[rune]bool
	faces        map[int]*faceEntry
	glyphs       *lruCache[glyphKey, *cachedGlyph]
}

func newFontSet(f *sfnt.Font) *fontSet {
	return &fontSet{
		sfntFont:     f,
		hasRuneCache: make(map[rune]bool, 128),
		faces:        make(map[int]*faceEntry),
		glyphs:       newLRUCache[glyphKey, *cachedGlyph](defaultAlphaGlyphCacheCap, 0),
	}
}

func (fs *fontSet) hasRune(r rune) bool {
	if fs == nil || fs.sfntFont == nil {
		return false
	}
	fs.mu.Lock()
	if r >= 0 && r < 128 {
		if st := fs.hasASCII[r]; st != 0 {
			fs.mu.Unlock()
			return st == 2
		}
		idx, err := fs.sfntFont.GlyphIndex(&fs.sfntBuf, r)
		ok := err == nil && idx != 0
		if ok {
			fs.hasASCII[r] = 2
		} else {
			fs.hasASCII[r] = 1
		}
		fs.mu.Unlock()
		return ok
	}
	if ok, cached := fs.hasRuneCache[r]; cached {
		fs.mu.Unlock()
		return ok
	}
	idx, err := fs.sfntFont.GlyphIndex(&fs.sfntBuf, r)
	ok := err == nil && idx != 0
	fs.hasRuneCache[r] = ok
	fs.mu.Unlock()
	return ok
}

func (fs *fontSet) getFace(sizePx int) *faceEntry {
	if sizePx < 6 {
		sizePx = 6
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if fe, ok := fs.faces[sizePx]; ok {
		return fe
	}
	face, err := opentype.NewFace(fs.sfntFont, &opentype.FaceOptions{
		Size:    float64(sizePx),
		DPI:     72,
		Hinting: font.HintingNone,
	})
	if err != nil {
		return nil
	}
	m := face.Metrics()
	rawAscent := m.Ascent.Round()
	rawDescent := m.Descent.Round()
	lineH := m.Height.Round()
	halfLeading := 0
	if leading := lineH - (rawAscent + rawDescent); leading > 0 {
		halfLeading = leading / 2
	}
	capH := m.CapHeight.Round()
	if capH <= 0 {
		if bounds, _, ok := face.GlyphBounds('0'); ok {
			if h := (-bounds.Min.Y).Round(); h > 0 {
				capH = h
			}
		}
	}
	if capH <= 0 {
		capH = int(math.Round(float64(rawAscent) * 0.72))
	}
	fe := &faceEntry{
		face:       face,
		ascent:     rawAscent + halfLeading,
		capHeight:  capH,
		lineHeight: lineH,
	}
	fs.faces[sizePx] = fe
	return fe
}

func (fs *fontSet) kern(sizePx int, prev, cur rune) fixed.Int26_6 {
	fe := fs.getFace(sizePx)
	if fe == nil {
		return 0
	}
	fs.mu.Lock()
	k := fe.face.Kern(prev, cur)
	fs.mu.Unlock()
	return k
}

func (fs *fontSet) getGlyph(r rune, sizePx int, subX uint8) *cachedGlyph {
	key := glyphKey{r: r, size: sizePx, subX: subX}
	if g, ok := fs.glyphs.Get(key); ok {
		return g
	}

	fe := fs.getFace(sizePx)
	if fe == nil {
		return nil
	}

	fs.mu.Lock()
	dot := fixed.Point26_6{X: fixed.Int26_6(subX) * 16, Y: 0}
	dr, mask, maskp, adv, ok := fe.face.Glyph(dot, r)
	g := &cachedGlyph{
		advance: adv,
	}
	if ok && !dr.Empty() && mask != nil {
		w := dr.Dx()
		h := dr.Dy()
		alpha := make([]byte, w*h)

		if alphaImg, isAlpha := mask.(*image.Alpha); isAlpha {
			for y := 0; y < h; y++ {
				srcOff := alphaImg.PixOffset(maskp.X, maskp.Y+y)
				copy(alpha[y*w:(y+1)*w], alphaImg.Pix[srcOff:srcOff+w])
			}
		} else {
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					_, _, _, a := mask.At(maskp.X+x, maskp.Y+y).RGBA()
					alpha[y*w+x] = uint8(a >> 8)
				}
			}
		}

		g.w = w
		g.h = h
		g.offX = dr.Min.X
		g.offY = dr.Min.Y
		g.alpha = alpha
		g.notEmpty = true
	}
	fs.mu.Unlock()

	fs.glyphs.Put(key, g, int64(len(g.alpha)))
	return g
}

// FontManager управляет начертаниями шрифтов (Regular, Bold, Mono), fallback-цепочкой и LRU-кешем глифов.
type FontManager struct {
	styles        map[FontStyle]*fontSet
	fallbacks     []*fontSet
	coloredGlyphs *lruCache[coloredGlyphKey, *coloredGlyph]
}

// NewFontFromBytes создаёт FontManager с основным шрифтом Regular из байтов TTF/OTF (удобно для //go:embed).
func NewFontFromBytes(data []byte) (*FontManager, error) {
	f, err := sfnt.Parse(data)
	if err != nil {
		return nil, err
	}
	return &FontManager{
		styles: map[FontStyle]*fontSet{
			FontRegular: newFontSet(f),
		},
		coloredGlyphs: newLRUCache[coloredGlyphKey, *coloredGlyph](defaultColoredGlyphCacheCap, defaultColoredGlyphCacheByte),
	}, nil
}

// NewFontFromFile загружает основной шрифт Regular из файла на диске.
func NewFontFromFile(path string) (*FontManager, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return NewFontFromBytes(data)
}

// RegisterFontBytes регистрирует дополнительное начертание (например, FontBold или FontMono) из байтов.
func (fm *FontManager) RegisterFontBytes(style FontStyle, data []byte) error {
	f, err := sfnt.Parse(data)
	if err != nil {
		return err
	}
	if fm.styles == nil {
		fm.styles = make(map[FontStyle]*fontSet)
	}
	fm.styles[style] = newFontSet(f)
	return nil
}

// RegisterFontFile регистрирует дополнительное начертание из файла на диске.
func (fm *FontManager) RegisterFontFile(style FontStyle, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return fm.RegisterFontBytes(style, data)
}

// AddFallbackBytes добавляет запасной шрифт в конец fallback-цепочки для отсутствующих символов.
func (fm *FontManager) AddFallbackBytes(data []byte) error {
	f, err := sfnt.Parse(data)
	if err != nil {
		return err
	}
	fm.fallbacks = append(fm.fallbacks, newFontSet(f))
	return nil
}

// AddFallbackFile добавляет запасной шрифт из файла в конец fallback-цепочки.
func (fm *FontManager) AddFallbackFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return fm.AddFallbackBytes(data)
}

func fcMatchFont(pattern string) string {
	if runtime.GOOS != "linux" {
		return ""
	}
	out, err := exec.Command("fc-match", "-f", "%{file}", pattern).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// LoadDefaultSystemFont загружает стандартный системный шрифт ОС, а также Bold, Mono и fallback-шрифты.
func LoadDefaultSystemFont() (*FontManager, error) {
	regularCandidates := []string{
		`C:\Windows\Fonts\segoeui.ttf`,
		`C:\Windows\Fonts\arial.ttf`,
		`C:\Windows\Fonts\tahoma.ttf`,
		`/System/Library/Fonts/SFNS.ttf`,
		`/System/Library/Fonts/Supplemental/Arial.ttf`,
		`/System/Library/Fonts/Supplemental/Tahoma.ttf`,
		`/Library/Fonts/Arial.ttf`,
		`/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf`,
		`/usr/share/fonts/TTF/DejaVuSans.ttf`,
		`/usr/share/fonts/dejavu-sans-fonts/DejaVuSans.ttf`,
		`/usr/share/fonts/dejavu/DejaVuSans.ttf`,
		`/usr/share/fonts/liberation-sans/LiberationSans-Regular.ttf`,
		`/usr/share/fonts/truetype/liberation/LiberationSans-Regular.ttf`,
		`/usr/share/fonts/google-noto/NotoSans-Regular.ttf`,
		`/usr/share/fonts/noto/NotoSans-Regular.ttf`,
		`/usr/share/fonts/truetype/noto/NotoSans-Regular.ttf`,
	}
	var fm *FontManager
	var lastErr error
	for _, p := range regularCandidates {
		loaded, err := NewFontFromFile(p)
		if err == nil {
			fm = loaded
			break
		}
		lastErr = err
	}
	if fm == nil {
		if p := fcMatchFont("sans-serif"); p != "" {
			if loaded, err := NewFontFromFile(p); err == nil {
				fm = loaded
			} else {
				lastErr = err
			}
		}
	}
	if fm == nil {
		return nil, lastErr
	}

	boldCandidates := []string{
		`C:\Windows\Fonts\segoeuib.ttf`,
		`C:\Windows\Fonts\arialbd.ttf`,
		`/System/Library/Fonts/Supplemental/Arial Bold.ttf`,
		`/Library/Fonts/Arial Bold.ttf`,
		`/System/Library/Fonts/SFNS.ttf`,
		`/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf`,
		`/usr/share/fonts/TTF/DejaVuSans-Bold.ttf`,
		`/usr/share/fonts/dejavu-sans-fonts/DejaVuSans-Bold.ttf`,
		`/usr/share/fonts/dejavu/DejaVuSans-Bold.ttf`,
		`/usr/share/fonts/liberation-sans/LiberationSans-Bold.ttf`,
		`/usr/share/fonts/truetype/liberation/LiberationSans-Bold.ttf`,
		`/usr/share/fonts/google-noto/NotoSans-Bold.ttf`,
		`/usr/share/fonts/noto/NotoSans-Bold.ttf`,
	}
	boldLoaded := false
	for _, p := range boldCandidates {
		if fm.RegisterFontFile(FontBold, p) == nil {
			boldLoaded = true
			break
		}
	}
	if !boldLoaded {
		if p := fcMatchFont("sans-serif:bold"); p != "" {
			_ = fm.RegisterFontFile(FontBold, p)
		}
	}

	monoCandidates := []string{
		`C:\Windows\Fonts\consola.ttf`,
		`C:\Windows\Fonts\cour.ttf`,
		`/System/Library/Fonts/SFNSMono.ttf`,
		`/System/Library/Fonts/Supplemental/Courier New.ttf`,
		`/Library/Fonts/Courier New.ttf`,
		`/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf`,
		`/usr/share/fonts/TTF/DejaVuSansMono.ttf`,
		`/usr/share/fonts/dejavu-sans-mono-fonts/DejaVuSansMono.ttf`,
		`/usr/share/fonts/dejavu/DejaVuSansMono.ttf`,
		`/usr/share/fonts/liberation-mono/LiberationMono-Regular.ttf`,
		`/usr/share/fonts/truetype/liberation/LiberationMono-Regular.ttf`,
		`/usr/share/fonts/google-noto/NotoSansMono-Regular.ttf`,
		`/usr/share/fonts/noto/NotoSansMono-Regular.ttf`,
	}
	monoLoaded := false
	for _, p := range monoCandidates {
		if fm.RegisterFontFile(FontMono, p) == nil {
			monoLoaded = true
			break
		}
	}
	if !monoLoaded {
		if p := fcMatchFont("monospace"); p != "" {
			_ = fm.RegisterFontFile(FontMono, p)
		}
	}

	fallbackCandidates := []string{
		`C:\Windows\Fonts\seguisym.ttf`,
		`C:\Windows\Fonts\arial.ttf`,
		`/System/Library/Fonts/Apple Symbols.ttf`,
		`/System/Library/Fonts/Supplemental/Arial.ttf`,
	}
	for _, p := range fallbackCandidates {
		_ = fm.AddFallbackFile(p)
	}

	return fm, nil
}

func (fm *FontManager) ensureColoredCache() *lruCache[coloredGlyphKey, *coloredGlyph] {
	if fm.coloredGlyphs == nil {
		fm.coloredGlyphs = newLRUCache[coloredGlyphKey, *coloredGlyph](defaultColoredGlyphCacheCap, defaultColoredGlyphCacheByte)
	}
	return fm.coloredGlyphs
}

// SetGlyphCacheCapacity задаёт максимальное число записей в LRU-кеше цветных и базовых глифов.
func (fm *FontManager) SetGlyphCacheCapacity(maxEntries int) {
	if fm == nil {
		return
	}
	if maxEntries < 1 {
		maxEntries = 1
	}
	fm.ensureColoredCache().SetLimits(maxEntries, defaultColoredGlyphCacheByte)
	for _, fs := range fm.styles {
		if fs != nil && fs.glyphs != nil {
			fs.glyphs.SetLimits(maxEntries, 0)
		}
	}
	for _, fb := range fm.fallbacks {
		if fb != nil && fb.glyphs != nil {
			fb.glyphs.SetLimits(maxEntries, 0)
		}
	}
}

// GlyphCacheStats возвращает число закешированных цветных глифов и занимаемую ими память в байтах.
func (fm *FontManager) GlyphCacheStats() (entries int, bytes int64) {
	if fm == nil || fm.coloredGlyphs == nil {
		return 0, 0
	}
	return fm.coloredGlyphs.Stats()
}

// ClearGlyphCache сбрасывает кеш растеризованных глифов.
func (fm *FontManager) ClearGlyphCache() {
	if fm == nil {
		return
	}
	if fm.coloredGlyphs != nil {
		fm.coloredGlyphs.Clear()
	}
	for _, fs := range fm.styles {
		if fs != nil && fs.glyphs != nil {
			fs.glyphs.Clear()
		}
	}
	for _, fb := range fm.fallbacks {
		if fb != nil && fb.glyphs != nil {
			fb.glyphs.Clear()
		}
	}
}

func (fm *FontManager) styleSet(style FontStyle) *fontSet {
	if fs, ok := fm.styles[style]; ok && fs != nil {
		return fs
	}
	return fm.styles[FontRegular]
}

func (fm *FontManager) resolveGlyphWithSet(style FontStyle, r rune, sizePx int, subX uint8) (*cachedGlyph, *fontSet) {
	if sizePx < 6 {
		sizePx = 6
	}
	primary := fm.styleSet(style)
	if primary == nil {
		return nil, nil
	}
	if r <= ' ' || primary.hasRune(r) {
		return primary.getGlyph(r, sizePx, subX), primary
	}
	for _, fb := range fm.fallbacks {
		if fb.hasRune(r) {
			return fb.getGlyph(r, sizePx, subX), fb
		}
	}
	return primary.getGlyph(r, sizePx, subX), primary
}

func (fm *FontManager) resolveColoredGlyph(style FontStyle, r rune, sizePx int, subX uint8, col Color) (*coloredGlyph, *fontSet) {
	if sizePx < 6 {
		sizePx = 6
	}
	g, usedSet := fm.resolveGlyphWithSet(style, r, sizePx, subX)
	if g == nil {
		return nil, nil
	}

	cache := fm.ensureColoredCache()
	key := coloredGlyphKey{
		style: style,
		r:     r,
		size:  sizePx,
		subX:  subX,
		color: col,
	}
	if cg, ok := cache.Get(key); ok {
		return cg, usedSet
	}

	cg := &coloredGlyph{
		w:        g.w,
		h:        g.h,
		offX:     g.offX,
		offY:     g.offY,
		advance:  g.advance,
		notEmpty: g.notEmpty,
	}
	if g.notEmpty && len(g.alpha) == g.w*g.h {
		bgra := make([]byte, g.w*g.h*4)
		for i, cov := range g.alpha {
			if cov == 0 {
				continue
			}
			a := (uint32(col.A)*uint32(cov) + 127) / 255
			if a == 0 {
				continue
			}
			off := i * 4
			if a >= 255 {
				bgra[off+0] = col.B
				bgra[off+1] = col.G
				bgra[off+2] = col.R
				bgra[off+3] = 255
			} else {
				bgra[off+0] = uint8((uint32(col.B)*a + 127) / 255)
				bgra[off+1] = uint8((uint32(col.G)*a + 127) / 255)
				bgra[off+2] = uint8((uint32(col.R)*a + 127) / 255)
				bgra[off+3] = uint8(a)
			}
		}
		cg.bgra = bgra
	}

	cache.Put(key, cg, int64(len(cg.bgra)))
	return cg, usedSet
}

func (fm *FontManager) resolveFontSet(style FontStyle, r rune) *fontSet {
	primary := fm.styleSet(style)
	if primary == nil {
		return nil
	}
	if r <= ' ' || primary.hasRune(r) {
		return primary
	}
	for _, fb := range fm.fallbacks {
		if fb.hasRune(r) {
			return fb
		}
	}
	return primary
}

func (fm *FontManager) resolveColoredGlyphForSet(usedSet *fontSet, style FontStyle, r rune, sizePx int, subX uint8, col Color) *coloredGlyph {
	if usedSet == nil {
		return nil
	}
	if sizePx < 6 {
		sizePx = 6
	}
	cache := fm.ensureColoredCache()
	key := coloredGlyphKey{
		style: style,
		r:     r,
		size:  sizePx,
		subX:  subX,
		color: col,
	}
	if cg, ok := cache.Get(key); ok {
		return cg
	}

	g := usedSet.getGlyph(r, sizePx, subX)
	if g == nil {
		return nil
	}

	cg := &coloredGlyph{
		w:        g.w,
		h:        g.h,
		offX:     g.offX,
		offY:     g.offY,
		advance:  g.advance,
		notEmpty: g.notEmpty,
	}
	if g.notEmpty && len(g.alpha) == g.w*g.h {
		bgra := make([]byte, g.w*g.h*4)
		for i, cov := range g.alpha {
			if cov == 0 {
				continue
			}
			a := (uint32(col.A)*uint32(cov) + 127) / 255
			if a == 0 {
				continue
			}
			off := i * 4
			if a >= 255 {
				bgra[off+0] = col.B
				bgra[off+1] = col.G
				bgra[off+2] = col.R
				bgra[off+3] = 255
			} else {
				bgra[off+0] = uint8((uint32(col.B)*a + 127) / 255)
				bgra[off+1] = uint8((uint32(col.G)*a + 127) / 255)
				bgra[off+2] = uint8((uint32(col.R)*a + 127) / 255)
				bgra[off+3] = uint8(a)
			}
		}
		cg.bgra = bgra
	}

	cache.Put(key, cg, int64(len(cg.bgra)))
	return cg
}

// MeasureText возвращает ширину и высоту строки в пикселях для начертания Regular.
func (fm *FontManager) MeasureText(text string, sizePx int) (int, int) {
	return fm.MeasureTextStyled(text, sizePx, FontRegular)
}

// MeasureTextStyled возвращает ширину и высоту строки в пикселях для указанного начертания.
func (fm *FontManager) MeasureTextStyled(text string, sizePx int, style FontStyle) (int, int) {
	return fm.MeasureTextWithOptions(text, sizePx, TextRenderOptions{Style: style})
}

// CenterTextY возвращает координату Y верхнего края строки для оптического вертикального
// центрирования однострочного текста (по центру CapHeight) внутри области [boxY, boxY+boxH).
func (fm *FontManager) CenterTextY(boxY, boxH, sizePx int, style FontStyle) int {
	if fm == nil {
		return boxY + (boxH-sizePx)/2
	}
	fs := fm.styleSet(style)
	if fs == nil {
		return boxY + (boxH-sizePx)/2
	}
	fe := fs.getFace(sizePx)
	if fe == nil {
		return boxY + (boxH-sizePx)/2
	}
	return boxY + (boxH+fe.capHeight)/2 - fe.ascent
}

// MeasureTextWithOptions возвращает ширину и высоту строки в пикселях с учётом начертания и межбуквенного интервала.
func (fm *FontManager) MeasureTextWithOptions(text string, sizePx int, opts TextRenderOptions) (int, int) {
	if fm == nil {
		return 0, sizePx
	}
	fs := fm.styleSet(opts.Style)
	if fs == nil {
		return 0, sizePx
	}
	fe := fs.getFace(sizePx)
	if fe == nil {
		return 0, sizePx
	}
	if text == "" {
		return 0, fe.lineHeight
	}
	if sizePx < 6 {
		sizePx = 6
	}
	var penX fixed.Int26_6
	var prevR rune
	var prevSet *fontSet
	spacing := fixed.Int26_6(math.Round(float64(opts.LetterSpacingPx) * 64))
	for _, r := range text {
		curSet := fm.resolveFontSet(opts.Style, r)
		if curSet == nil {
			continue
		}
		if prevSet != nil {
			penX += spacing
			if curSet == prevSet {
				penX += curSet.kern(sizePx, prevR, r)
			}
		}
		if g := curSet.getGlyph(r, sizePx, 0); g != nil {
			penX += g.advance
		}
		prevR = r
		prevSet = curSet
	}
	return penX.Ceil(), fe.lineHeight
}

// FitRunesWidth за один линейный проход O(N) без аллокаций вычисляет максимальное число рун
// от начала среза runes, помещающихся в ширину maxW пикселей, и их суммарную ширину.
func (fm *FontManager) FitRunesWidth(runes []rune, maxW, sizePx int, opts TextRenderOptions) (count int, width int) {
	if fm == nil || len(runes) == 0 || maxW <= 0 {
		return 0, 0
	}
	if sizePx < 6 {
		sizePx = 6
	}
	var penX fixed.Int26_6
	var prevR rune
	var prevSet *fontSet
	spacing := fixed.Int26_6(math.Round(float64(opts.LetterSpacingPx) * 64))

	for i, r := range runes {
		curSet := fm.resolveFontSet(opts.Style, r)
		nextPenX := penX
		if curSet != nil {
			if prevSet != nil {
				nextPenX += spacing
				if curSet == prevSet {
					nextPenX += curSet.kern(sizePx, prevR, r)
				}
			}
			if g := curSet.getGlyph(r, sizePx, 0); g != nil {
				nextPenX += g.advance
			}
		}
		if nextPenX.Ceil() > maxW {
			return i, penX.Ceil()
		}
		penX = nextPenX
		if curSet != nil {
			prevR = r
			prevSet = curSet
		}
	}
	return len(runes), penX.Ceil()
}

// DrawText рисует строку текста начертанием Regular, где (x, y) — левый верхний угол строки.
func (fm *FontManager) DrawText(c *Canvas, x, y int, text string, sizePx int, col Color) {
	fm.DrawTextStyled(c, x, y, text, sizePx, col, FontRegular)
}

// DrawTextStyled рисует строку текста указанным начертанием.
func (fm *FontManager) DrawTextStyled(c *Canvas, x, y int, text string, sizePx int, col Color, style FontStyle) {
	fm.DrawTextWithOptions(c, x, y, text, sizePx, col, TextRenderOptions{Style: style})
}

// DrawTextWithOptions рисует строку текста с учётом начертания, межбуквенного интервала и тени.
func (fm *FontManager) DrawTextWithOptions(c *Canvas, x, y int, text string, sizePx int, col Color, opts TextRenderOptions) {
	if fm == nil || c == nil || text == "" {
		return
	}
	if opts.Shadow != nil && opts.Shadow.Color.A > 0 {
		fm.drawTextShadow(c, x, y, text, sizePx, opts)
	}
	if col.A == 0 {
		return
	}
	fm.drawTextCore(c, x, y, text, sizePx, col, opts.Style, opts.LetterSpacingPx)
}

func (fm *FontManager) drawTextCore(c *Canvas, x, y int, text string, sizePx int, col Color, style FontStyle, letterSpacingPx float32) {
	fs := fm.styleSet(style)
	if fs == nil {
		return
	}
	fe := fs.getFace(sizePx)
	if fe == nil {
		return
	}
	if sizePx < 6 {
		sizePx = 6
	}

	clip := c.CurrentClip()
	if clip.Empty() || y >= clip.Y+clip.H || y+fe.lineHeight <= clip.Y {
		return
	}

	penX := fixed.I(x)
	baselineY := y + fe.ascent
	spacing := fixed.Int26_6(math.Round(float64(letterSpacingPx) * 64))
	var dirty Rect
	var prevR rune
	var prevSet *fontSet

	for _, r := range text {
		curSet := fm.resolveFontSet(style, r)
		if curSet == nil {
			continue
		}
		if prevSet != nil {
			penX += spacing
			if curSet == prevSet {
				penX += curSet.kern(sizePx, prevR, r)
			}
		}
		subX := uint8((penX & 63) >> 4)
		cg := fm.resolveColoredGlyphForSet(curSet, style, r, sizePx, subX, col)
		if cg == nil {
			prevR = r
			prevSet = curSet
			continue
		}
		if cg.notEmpty && len(cg.bgra) == cg.w*cg.h*4 {
			gx := int(penX>>6) + cg.offX
			gy := baselineY + cg.offY

			// Быстрая проверка видимости глифа относительно клипа
			if gx+cg.w > clip.X && gx < clip.X+clip.W && gy+cg.h > clip.Y && gy < clip.Y+clip.H {
				startY := maxInt(0, clip.Y-gy)
				endY := minInt(cg.h, clip.Y+clip.H-gy)
				startX := maxInt(0, clip.X-gx)
				endX := minInt(cg.w, clip.X+clip.W-gx)
				dirty = dirty.Union(Rect{
					X: gx + startX,
					Y: gy + startY,
					W: endX - startX,
					H: endY - startY,
				})

				for py := startY; py < endY; py++ {
					srcRow := (py*cg.w + startX) * 4
					dstRow := ((gy+py)*c.Width + (gx + startX)) * 4
					spanW := endX - startX
					for px := 0; px < spanW; px++ {
						so := srcRow + px*4
						a := cg.bgra[so+3]
						if a == 0 {
							continue
						}
						do := dstRow + px*4
						if a == 255 {
							c.Pixels[do+0] = cg.bgra[so+0]
							c.Pixels[do+1] = cg.bgra[so+1]
							c.Pixels[do+2] = cg.bgra[so+2]
							c.Pixels[do+3] = 255
							continue
						}
						if c.Pixels[do+3] != 255 {
							blendPremulOverStraight(c.Pixels, do, uint32(cg.bgra[so+0]), uint32(cg.bgra[so+1]), uint32(cg.bgra[so+2]), uint32(a))
							continue
						}
						invA := uint32(255 - a)
						b := uint32(cg.bgra[so+0]) + (uint32(c.Pixels[do+0])*invA+127)/255
						g := uint32(cg.bgra[so+1]) + (uint32(c.Pixels[do+1])*invA+127)/255
						r := uint32(cg.bgra[so+2]) + (uint32(c.Pixels[do+2])*invA+127)/255
						if b > 255 {
							b = 255
						}
						if g > 255 {
							g = 255
						}
						if r > 255 {
							r = 255
						}
						c.Pixels[do+0] = uint8(b)
						c.Pixels[do+1] = uint8(g)
						c.Pixels[do+2] = uint8(r)
						c.Pixels[do+3] = 255
					}
				}
			}
		}
		penX += cg.advance
		prevR = r
		prevSet = curSet
	}

	if !dirty.Empty() {
		c.AddDirtyRect(dirty)
	}
}

func (fm *FontManager) drawTextShadow(c *Canvas, x, y int, text string, sizePx int, opts TextRenderOptions) {
	sh := opts.Shadow
	if sh == nil || sh.Color.A == 0 {
		return
	}
	offX := int(math.Round(float64(sh.OffsetX)))
	offY := int(math.Round(float64(sh.OffsetY)))
	if sh.Blur <= 0.5 {
		fm.drawTextCore(c, x+offX, y+offY, text, sizePx, sh.Color, opts.Style, opts.LetterSpacingPx)
		return
	}

	fs := fm.styleSet(opts.Style)
	if fs == nil {
		return
	}
	fe := fs.getFace(sizePx)
	if fe == nil {
		return
	}
	if sizePx < 6 {
		sizePx = 6
	}

	rad := int(math.Ceil(float64(sh.Blur)))
	if rad > 48 {
		rad = 48
	}
	tw, th := fm.MeasureTextWithOptions(text, sizePx, opts)
	if tw <= 0 || th <= 0 {
		return
	}
	pad := rad + 4
	maskW := tw + pad*2
	maskH := th + pad*2

	dstX := x + offX - pad
	dstY := y + offY - pad
	clip := c.CurrentClip()
	area := clip.Intersect(Rect{X: dstX, Y: dstY, W: maskW, H: maskH})
	if area.Empty() {
		return
	}

	mask := make([]byte, maskW*maskH)
	penX := fixed.I(pad)
	baselineY := pad + fe.ascent
	spacing := fixed.Int26_6(math.Round(float64(opts.LetterSpacingPx) * 64))
	var prevR rune
	var prevSet *fontSet

	for _, r := range text {
		curSet := fm.resolveFontSet(opts.Style, r)
		if curSet == nil {
			continue
		}
		if prevSet != nil {
			penX += spacing
			if curSet == prevSet {
				penX += curSet.kern(sizePx, prevR, r)
			}
		}
		subX := uint8((penX & 63) >> 4)
		g := curSet.getGlyph(r, sizePx, subX)
		if g == nil {
			prevR = r
			prevSet = curSet
			continue
		}
		if g.notEmpty && len(g.alpha) == g.w*g.h {
			gx := int(penX>>6) + g.offX
			gy := baselineY + g.offY
			for py := 0; py < g.h; py++ {
				my := gy + py
				if my < 0 || my >= maskH {
					continue
				}
				for px := 0; px < g.w; px++ {
					mx := gx + px
					if mx < 0 || mx >= maskW {
						continue
					}
					a := g.alpha[py*g.w+px]
					if a > mask[my*maskW+mx] {
						mask[my*maskW+mx] = a
					}
				}
			}
		}
		penX += g.advance
		prevR = r
		prevSet = curSet
	}

	// Размытие 3 проходами box blur для мягкого свечения
	blurAlphaMask(mask, maskW, maskH, rad)

	col := sh.Color
	c.AddDirtyRect(area)
	for py := area.Y; py < area.Y+area.H; py++ {
		my := py - dstY
		srcRow := my * maskW
		dstRow := py * c.Width * 4
		for px := area.X; px < area.X+area.W; px++ {
			ma := uint32(mask[srcRow+(px-dstX)])
			if ma == 0 {
				continue
			}
			a := (uint32(col.A)*ma + 127) / 255
			if a == 0 {
				continue
			}
			do := dstRow + px*4
			if a >= 255 {
				c.Pixels[do+0] = col.B
				c.Pixels[do+1] = col.G
				c.Pixels[do+2] = col.R
				c.Pixels[do+3] = 255
				continue
			}
			dstA := uint32(c.Pixels[do+3])
			if dstA == 255 {
				sb := (uint32(col.B)*a + 127) / 255
				sg := (uint32(col.G)*a + 127) / 255
				sr := (uint32(col.R)*a + 127) / 255
				invA := 255 - a
				b := sb + (uint32(c.Pixels[do+0])*invA+127)/255
				g := sg + (uint32(c.Pixels[do+1])*invA+127)/255
				r := sr + (uint32(c.Pixels[do+2])*invA+127)/255
				if b > 255 {
					b = 255
				}
				if g > 255 {
					g = 255
				}
				if r > 255 {
					r = 255
				}
				c.Pixels[do+0] = uint8(b)
				c.Pixels[do+1] = uint8(g)
				c.Pixels[do+2] = uint8(r)
				c.Pixels[do+3] = 255
				continue
			}
			if dstA == 0 {
				c.Pixels[do+0] = col.B
				c.Pixels[do+1] = col.G
				c.Pixels[do+2] = col.R
				c.Pixels[do+3] = uint8(a)
				continue
			}
			dstWeight := (dstA*(255-a) + 127) / 255
			outA := a + dstWeight
			if outA > 255 {
				outA = 255
			}
			c.Pixels[do+0] = uint8((uint32(col.B)*a + uint32(c.Pixels[do+0])*dstWeight + outA/2) / outA)
			c.Pixels[do+1] = uint8((uint32(col.G)*a + uint32(c.Pixels[do+1])*dstWeight + outA/2) / outA)
			c.Pixels[do+2] = uint8((uint32(col.R)*a + uint32(c.Pixels[do+2])*dstWeight + outA/2) / outA)
			c.Pixels[do+3] = uint8(outA)
		}
	}
}

// blendPremulOverStraight смешивает premultiplied-источник (sb, sg, sr, a) поверх straight-alpha буфера с dstA < 255.
func blendPremulOverStraight(dst []byte, do int, sb, sg, sr, a uint32) {
	dstA := uint32(dst[do+3])
	if dstA == 0 {
		b := (sb*255 + a/2) / a
		g := (sg*255 + a/2) / a
		r := (sr*255 + a/2) / a
		if b > 255 {
			b = 255
		}
		if g > 255 {
			g = 255
		}
		if r > 255 {
			r = 255
		}
		dst[do+0] = uint8(b)
		dst[do+1] = uint8(g)
		dst[do+2] = uint8(r)
		dst[do+3] = uint8(a)
		return
	}
	dstWeight := (dstA*(255-a) + 127) / 255
	outA := a + dstWeight
	if outA > 255 {
		outA = 255
	}
	b := (sb*255 + uint32(dst[do+0])*dstWeight + outA/2) / outA
	g := (sg*255 + uint32(dst[do+1])*dstWeight + outA/2) / outA
	r := (sr*255 + uint32(dst[do+2])*dstWeight + outA/2) / outA
	if b > 255 {
		b = 255
	}
	if g > 255 {
		g = 255
	}
	if r > 255 {
		r = 255
	}
	dst[do+0] = uint8(b)
	dst[do+1] = uint8(g)
	dst[do+2] = uint8(r)
	dst[do+3] = uint8(outA)
}

func blurAlphaMask(mask []byte, w, h, rad int) {
	if rad <= 0 || w <= 0 || h <= 0 {
		return
	}
	// Делим радиус для 3 проходов, чтобы итоговое размытие соответствовало заданному blur
	r := maxInt(1, rad/2)
	tmp := make([]byte, w*h)
	for pass := 0; pass < 3; pass++ {
		alphaBoxBlurH(mask, tmp, w, h, r)
		alphaBoxBlurV(tmp, mask, w, h, r)
	}
}

func alphaBoxBlurH(src, dst []byte, w, h, r int) {
	div := r*2 + 1
	for y := 0; y < h; y++ {
		row := y * w
		sum := 0
		for i := -r; i <= r; i++ {
			x := i
			if x < 0 {
				x = 0
			} else if x >= w {
				x = w - 1
			}
			sum += int(src[row+x])
		}
		for x := 0; x < w; x++ {
			dst[row+x] = byte(sum / div)
			xOut := x - r
			if xOut < 0 {
				xOut = 0
			}
			xIn := x + r + 1
			if xIn >= w {
				xIn = w - 1
			}
			sum += int(src[row+xIn]) - int(src[row+xOut])
		}
	}
}

func alphaBoxBlurV(src, dst []byte, w, h, r int) {
	div := r*2 + 1
	for x := 0; x < w; x++ {
		sum := 0
		for i := -r; i <= r; i++ {
			y := i
			if y < 0 {
				y = 0
			} else if y >= h {
				y = h - 1
			}
			sum += int(src[y*w+x])
		}
		for y := 0; y < h; y++ {
			dst[y*w+x] = byte(sum / div)
			yOut := y - r
			if yOut < 0 {
				yOut = 0
			}
			yIn := y + r + 1
			if yIn >= h {
				yIn = h - 1
			}
			sum += int(src[yIn*w+x]) - int(src[yOut*w+x])
		}
	}
}
