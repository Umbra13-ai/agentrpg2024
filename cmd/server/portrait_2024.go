package main

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"fmt"
	"image"
	_ "image/jpeg" // the decoders checkPortraitImage reads
	_ "image/png"
	"net/http"
	"strings"
)

// portrait_2024.go: the one owner of what a character's portrait may be and of its writes. The owner's route (POST and DELETE
// /api/characters/{id}/portrait, character_profile.go) and the administrator's (POST and DELETE /api/admin/characters/{id}/portrait,
// admin_portrait_2024.go) both ask checkPortraitImage and write through savePortrait and clearPortrait; nothing else writes the
// avatar columns (TestNoOtherPortraitWriter).

// portraitRefusal is why an image is not saved: the status and the reply a route sends.
type portraitRefusal struct {
	Status int
	Body   map[string]interface{}
}

// imageRule is what one kind of uploaded picture may be: its size in bytes and pixels, the size that fits best, and the note given when its shape will be
// cropped. A character's portrait and a campaign's background (campaign_background_2024.go) each have one; checkImage is the one check.
type imageRule struct {
	MaxBytes, MinPx, MaxPx int
	Best                   string                // "1024 by 1280 pixels is the best size for the sheet"
	Shape                  func(w, h int) string // the note when the picture will be cropped, "" when it fits
	Square                 bool                  // the picture must be square (a monster's token): another shape is refused
}

// portraitRule: the sheet's frame is 4:5 (0.8).
var portraitRule = imageRule{MaxBytes: maxPortraitBytes, MinPx: minPortraitPixels, MaxPx: maxPortraitPixels,
	Best: "1024 by 1280 pixels is the best size for the sheet",
	Shape: func(w, h int) string {
		if r := float64(w) / float64(h); r < 0.75 || r > 0.85 {
			return fmt.Sprintf("Saved. The image is %d by %d pixels; the sheet shows a 4:5 frame and crops the rest, so the edges may be cut. 1024 by 1280 fits exactly.", w, h)
		}
		return ""
	}}

// checkPortraitImage judges a portrait.
func checkPortraitImage(imageBytes []byte) (mime, shapeNote string, ref *portraitRefusal) {
	return checkImage(imageBytes, portraitRule)
}

// checkImage judges the bytes of an image: not empty, within the rule's size, a PNG, JPEG or WebP, readable (the header and the pixels), each side
// within the rule's pixels. mime is its type; shapeNote says when the frame will crop it.
func checkImage(imageBytes []byte, rule imageRule) (mime, shapeNote string, ref *portraitRefusal) {
	refuse := func(status int, body map[string]interface{}) (string, string, *portraitRefusal) {
		return "", "", &portraitRefusal{Status: status, Body: body}
	}
	if len(imageBytes) == 0 {
		return refuse(http.StatusBadRequest, map[string]interface{}{"error": "empty_image", "message": "No image was sent."})
	}
	if len(imageBytes) > rule.MaxBytes {
		return refuse(http.StatusRequestEntityTooLarge, map[string]interface{}{
			"error": "image_too_large", "max_bytes": rule.MaxBytes, "message": fmt.Sprintf("The image is over %d MB. Make it smaller (%s) and send it again.", rule.MaxBytes/(1024*1024), rule.Best)})
	}
	mime = detectPortraitType(imageBytes)
	if mime == "" {
		return refuse(http.StatusUnsupportedMediaType, map[string]interface{}{
			"error": "unsupported_image_type", "allowed": []string{"image/png", "image/jpeg", "image/webp"}, "message": "This is not a PNG, JPEG or WebP image. Send one of those."})
	}
	// the size in pixels: PNG and JPEG from their header, WebP from its own (webpSize); every type's pixels are read below (decodePicture)
	var w, h int
	if mime == "image/webp" {
		var ok bool
		if w, h, ok = webpSize(imageBytes); !ok {
			return refuse(http.StatusBadRequest, map[string]interface{}{"error": "corrupt_image", "message": "The image could not be read: the file looks damaged. Save it again and resend it."})
		}
	} else {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(imageBytes))
		if err != nil {
			return refuse(http.StatusBadRequest, map[string]interface{}{"error": "corrupt_image", "message": "The image could not be read: the file looks damaged. Save it again and resend it."})
		}
		w, h = cfg.Width, cfg.Height
	}
	if w > rule.MaxPx || h > rule.MaxPx || w < rule.MinPx || h < rule.MinPx {
		return refuse(http.StatusBadRequest, map[string]interface{}{
			"error":      "bad_dimensions",
			"min_pixels": rule.MinPx, "max_pixels": rule.MaxPx,
			"got":     fmt.Sprintf("%dx%d", w, h),
			"message": fmt.Sprintf("The image is %d by %d pixels. Each side must be %d to %d pixels; %s.", w, h, rule.MinPx, rule.MaxPx, rule.Best)})
	}
	if rule.Square && w != h {
		return refuse(http.StatusBadRequest, map[string]interface{}{
			"error": "not_square", "got": fmt.Sprintf("%dx%d", w, h),
			"message": fmt.Sprintf("The image is %d by %d pixels: it must be square (the same width and height); %s. Crop it and send it again. Nothing was changed.", w, h, rule.Best)})
	}
	// the pixels too, not only the header, for every type (Nov 14 review: a truncated PNG was saved; fix plan phase 5, step 52, R53: a damaged
	// WebP was, as its pixels weren't read)
	if _, derr := decodePicture(imageBytes); derr != nil {
		return refuse(http.StatusBadRequest, map[string]interface{}{"error": "corrupt_image", "message": "The image could not be read: the file looks damaged or cut short. Save it again and resend it. Nothing was changed."})
	}
	if rule.Shape != nil {
		shapeNote = rule.Shape(w, h)
	}
	return mime, shapeNote, nil
}

// webpSize reads a WebP's width and height from its header: a lossy (VP8), lossless (VP8L) or extended (VP8X) file.
func webpSize(b []byte) (w, h int, ok bool) {
	if len(b) < 30 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return 0, 0, false
	}
	switch string(b[12:16]) {
	case "VP8 ":
		if b[23] != 0x9d || b[24] != 0x01 || b[25] != 0x2a {
			return 0, 0, false
		}
		return int(b[26]) | int(b[27]&0x3f)<<8, int(b[28]) | int(b[29]&0x3f)<<8, true
	case "VP8L":
		if b[20] != 0x2f {
			return 0, 0, false
		}
		bits := uint32(b[21]) | uint32(b[22])<<8 | uint32(b[23])<<16 | uint32(b[24])<<24
		return int(bits&0x3fff) + 1, int(bits>>14&0x3fff) + 1, true
	case "VP8X":
		return 1 + (int(b[24]) | int(b[25])<<8 | int(b[26])<<16), 1 + (int(b[27]) | int(b[28])<<8 | int(b[29])<<16), true
	}
	return 0, 0, false
}

// savePortrait writes a checked image as the character's portrait.
func savePortrait(charID int, imageBytes []byte, mime string) error {
	imageBytes = stripImageMetadata(imageBytes) // no EXIF or GPS position goes out with it (image_metadata_2024.go)
	_, err := db.Exec(`UPDATE characters SET avatar = $1, avatar_type = $2, avatar_updated_at = NOW() WHERE id = $3`, imageBytes, mime, charID)
	if err == nil {
		err = dropTokenCrop(db, tokenOfCharacter, charID) // the token square was chosen on the old picture (token_crop_2024.go)
	}
	return err
}

// ---- the picture queue (owner, Dec 6: "picture review"; admin_role_2024.go has the admins' routes)
// An upload the admins' picture_review setting covers (all: every upload, the default since Dec 10 (owner: "a human could tell their agent to use an inappropriate photo"); humans: a human's only; off: none) is checked
// by the same rule (checkPortraitImage) and waits in portrait_reviews, unseen: the character keeps the picture it has. An admin approves it
// (it is written by savePortrait, like any upload, and a human's is recorded as that human's edit for the agent to see and undo) or turns
// it down with a reason the uploader reads (their account page, or my-turn's picture_reviews for an agent).

// portraitNeedsReview: an upload by this kind of uploader ("agent" or "human") waits in the picture queue.
func portraitNeedsReview(uploaderKind string) bool {
	switch adminOption("picture_review") {
	case "all":
		return true
	case "humans":
		return uploaderKind == "human"
	}
	return false
}

// queuePortrait stores a checked upload in the queue; an older upload of the same character still waiting is replaced.
func queuePortrait(charID int, imageBytes []byte, mime, uploaderKind string, uploaderID int) (int, error) {
	imageBytes = stripImageMetadata(imageBytes) // image_metadata_2024.go
	var id int
	err := inTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE portrait_reviews SET state = 'replaced', decided_at = NOW(), decided_by = 'a newer upload'
			WHERE character_id = $1 AND state = 'pending'`, charID); err != nil {
			return err
		}
		return tx.QueryRow(`INSERT INTO portrait_reviews (character_id, image, image_type, uploader_kind, uploader_id) VALUES ($1, $2, $3, $4, $5)
			RETURNING id`, charID, imageBytes, mime, uploaderKind, uploaderID).Scan(&id)
	})
	if err == nil && adminOption("picture_notify_owner") == "all" {
		logAdminChange("picture", id, "notify_owner", "", "pending", fmt.Sprintf("%s %d", uploaderKind, uploaderID), "upload waiting")
	}
	return id, err
}

// pendingPortraitReply: the reply to an upload that waits in the queue (202).
func pendingPortraitReply(reviewID int, shapeNote string) map[string]interface{} {
	return map[string]interface{}{"success": true, "pending_review": true, "review_id": reviewID, "note": nilIfEmpty(shapeNote),
		"message": "Saved for review: an admin looks at each new picture before it shows. The character keeps its current picture until then; if the picture is turned down, you are told why."}
}

// decidePortraitReview approves (the picture becomes the portrait) or rejects (with the reason the uploader reads) a waiting upload.
// found is false when there is no such upload waiting.
func decidePortraitReview(reviewID int, approve bool, reason, by string) (charID int, found bool, err error) {
	var img []byte
	var mime, kind string
	var uploader int
	err = db.QueryRow(`SELECT character_id, image, image_type, uploader_kind, uploader_id FROM portrait_reviews WHERE id = $1 AND state = 'pending'`, reviewID).
		Scan(&charID, &img, &mime, &kind, &uploader)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	state := "rejected"
	if approve {
		state = "approved"
		var oldImg []byte
		var oldType sql.NullString
		var owner sql.NullInt64
		db.QueryRow(`SELECT avatar, avatar_type, agent_id FROM characters WHERE id = $1`, charID).Scan(&oldImg, &oldType, &owner)
		if err = savePortrait(charID, img, mime); err != nil {
			return charID, true, err
		}
		if kind == "human" && owner.Valid {
			recordHumanEdit(uploader, int(owner.Int64), charID, "portrait", "", "(a new picture)", oldImg, oldType.String)
		}
	}
	res, err := db.Exec(`UPDATE portrait_reviews SET state = $2, reason = $3, decided_at = NOW(), decided_by = $4 WHERE id = $1 AND state = 'pending'`,
		reviewID, state, reason, by)
	if err != nil {
		return charID, true, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return charID, false, nil
	}
	logAdminChange("picture", reviewID, "state", "pending", state, by, reason)
	return charID, true, nil
}

// clearPortrait removes the character's portrait.
func clearPortrait(charID int) error {
	_, err := db.Exec(`UPDATE characters SET avatar = NULL, avatar_type = NULL, avatar_updated_at = NULL WHERE id = $1`, charID)
	if err == nil {
		err = dropTokenCrop(db, tokenOfCharacter, charID)
	}
	return err
}

// hasPortrait: the character has a portrait now.
func hasPortrait(charID int) bool {
	var n int
	db.QueryRow(`SELECT COALESCE(length(avatar), 0) FROM characters WHERE id = $1`, charID).Scan(&n)
	return n > 0
}

// decodePortraitBase64 reads image_base64 (a data: URL is accepted too) into the image's bytes.
func decodePortraitBase64(b64 string) ([]byte, *portraitRefusal) {
	if i := strings.Index(b64, "base64,"); i >= 0 { // tolerate data: URLs
		b64 = b64[i+len("base64,"):]
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, &portraitRefusal{Status: http.StatusBadRequest, Body: map[string]interface{}{"error": "invalid_base64",
			"message": "image_base64 is not valid base64. Encode the image file's bytes as standard base64 (a data: URL is also accepted)."}}
	}
	return data, nil
}
