package silotarget

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
)

func (c *Client) UploadImage(ctx context.Context, itemID, slot string, image []byte) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("type", slot); err != nil {
		return err
	}
	part, err := w.CreateFormFile("image", slot)
	if err != nil {
		return err
	}
	if _, err := part.Write(image); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	if err := c.send(ctx, http.MethodPost, "/admin/items/"+url.PathEscape(itemID)+"/images/upload", nil, w.FormDataContentType(), buf.Bytes(), nil, "upload "+slot); err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}
