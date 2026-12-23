package router

import (
	"bytes"
	"image"
	"image/color"
	draw "image/draw"
	"image/png"
	"io/fs"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	xdraw "golang.org/x/image/draw"
)

// setPresetIconRouter serves composed versions of the embedded preset icons without persisting generated files.
func setPresetIconRouter(router *gin.Engine, buildFS fs.FS) {
	router.GET("/api/preset-icon", func(c *gin.Context) {
		iconID, err := strconv.Atoi(c.Query("icon"))
		if err != nil || iconID < 1 {
			c.String(http.StatusBadRequest, "invalid icon")
			return
		}
		bg, ok := parseHexColor(c.Query("bg"))
		if !ok {
			c.String(http.StatusBadRequest, "invalid background color")
			return
		}
		fg, ok := parseHexColor(c.Query("fg"))
		if !ok {
			c.String(http.StatusBadRequest, "invalid icon color")
			return
		}

		const size, padding = 100, 24
		radius := size / 2
		if rawRadius := c.Query("radius"); rawRadius != "" {
			parsedRadius, parseErr := strconv.Atoi(rawRadius)
			if parseErr != nil || parsedRadius < 0 || parsedRadius > size/2 {
				c.String(http.StatusBadRequest, "invalid radius")
				return
			}
			radius = parsedRadius
		}

		source, err := buildFS.Open("static/images/icon/icon" + strconv.Itoa(iconID) + ".png")
		if err != nil {
			c.String(http.StatusNotFound, "icon not found")
			return
		}
		defer source.Close()
		src, err := png.Decode(source)
		if err != nil {
			c.String(http.StatusInternalServerError, "failed to decode icon")
			return
		}

		bounds := src.Bounds()
		maxDimension := max(bounds.Dx(), bounds.Dy())
		if maxDimension <= 0 {
			c.String(http.StatusInternalServerError, "invalid icon dimensions")
			return
		}
		scale := float64(size-2*padding) / float64(maxDimension)
		width := max(1, int(float64(bounds.Dx())*scale+0.5))
		height := max(1, int(float64(bounds.Dy())*scale+0.5))
		scaled := image.NewNRGBA(image.Rect(0, 0, width, height))
		xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), src, bounds, xdraw.Src, nil)

		const shapeScale = 4
		shapeSize := size * shapeScale
		backgroundShape := image.NewNRGBA(image.Rect(0, 0, shapeSize, shapeSize))
		for y := 0; y < shapeSize; y++ {
			for x := 0; x < shapeSize; x++ {
				if isInsidePresetIconShape(x, y, shapeSize, radius*shapeScale) {
					backgroundShape.SetNRGBA(x, y, bg)
				}
			}
		}

		dst := image.NewNRGBA(image.Rect(0, 0, size, size))
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), backgroundShape, backgroundShape.Bounds(), xdraw.Src, nil)

		offsetX, offsetY := (size-width)/2, (size-height)/2
		overlay := image.NewNRGBA(image.Rect(0, 0, width, height))
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				alpha := scaled.NRGBAAt(x, y).A
				if alpha == 0 {
					continue
				}
				overlay.SetNRGBA(x, y, color.NRGBA{
					R: fg.R,
					G: fg.G,
					B: fg.B,
					A: alpha,
				})
			}
		}
		draw.Draw(dst, image.Rect(offsetX, offsetY, offsetX+width, offsetY+height), overlay, image.Point{}, draw.Over)

		var output bytes.Buffer
		if err := png.Encode(&output, dst); err != nil {
			c.String(http.StatusInternalServerError, "failed to encode icon")
			return
		}
		c.Header("Cache-Control", "public, max-age=86400")
		c.Data(http.StatusOK, "image/png", output.Bytes())
	})
}

func isInsidePresetIconShape(x, y, size, radius int) bool {
	if radius >= size/2 {
		dx := float64(x) + 0.5 - float64(size)/2
		dy := float64(y) + 0.5 - float64(size)/2
		return dx*dx+dy*dy <= float64(radius*radius)
	}

	px := float64(x) + 0.5
	py := float64(y) + 0.5
	cx := min(max(px, float64(radius)), float64(size-radius))
	cy := min(max(py, float64(radius)), float64(size-radius))
	dx := px - cx
	dy := py - cy
	return dx*dx+dy*dy <= float64(radius*radius)
}

func parseHexColor(value string) (color.NRGBA, bool) {
	value = strings.TrimPrefix(strings.TrimSpace(value), "#")
	if len(value) != 6 && len(value) != 8 {
		return color.NRGBA{}, false
	}
	parsed, err := strconv.ParseUint(value, 16, 32)
	if err != nil {
		return color.NRGBA{}, false
	}
	if len(value) == 6 {
		return color.NRGBA{
			R: uint8(parsed >> 16),
			G: uint8(parsed >> 8),
			B: uint8(parsed),
			A: 255,
		}, true
	}
	return color.NRGBA{
		R: uint8(parsed >> 24),
		G: uint8(parsed >> 16),
		B: uint8(parsed >> 8),
		A: uint8(parsed),
	}, true
}
