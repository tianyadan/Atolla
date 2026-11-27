package avatarpack

import (
	"image"
	"image/draw"

	xdraw "golang.org/x/image/draw"
)

func scaleNearest(src image.Image, size int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	xdraw.NearestNeighbor.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	return dst
}

func composeSprite(frames map[string][]image.Image, size int) *image.NRGBA {
	sheet := image.NewNRGBA(image.Rect(0, 0, FramesPerAction*size, len(Actions)*size))
	for row, action := range Actions {
		for col, frame := range frames[action] {
			scaled := scaleNearest(frame, size)
			dst := image.Rect(col*size, row*size, (col+1)*size, (row+1)*size)
			draw.Draw(sheet, dst, scaled, scaled.Bounds().Min, draw.Src)
		}
	}
	return sheet
}
