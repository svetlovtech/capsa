package embed

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// The image path of the OpenAI-compatible client, as the documented multimodal model takes it — Perplexity's Create
// Embeddings and Embeddings pages, looked up 2026-12-21: the models pplx-embed-v2-context-0.6b and
// pplx-embed-v2-context-9b take pictures, and the v1 models take text alone; a request holds text or pictures, never
// both; at most 96 pictures and 20 MB of base64 image data a request; a picture is a base64 data URI of a JPEG, a PNG
// or a WebP, not an animated one; input_type is document; the answer is base64_int8 — one signed byte a dimension,
// cast to float32 — and float is not an encoding the model answers. The request names no encoding: OpenRouter, the
// documented hosted setup, takes float and base64 alone (its Create embeddings page, looked up 2026-12-21), and a
// gateway that names the model under a prefix is asked in the shape both take — each endpoint answers in its own
// default — and the answer is read by its shape: an array of numbers, or base64 of one signed byte a dimension.

// ImageBatch is the most pictures one request carries, as the documented model bounds it.
const ImageBatch = 96

// ImageBatchBase64 is the most bytes of base64 image data one request carries, as the documented model bounds it.
const ImageBatchBase64 = 20 * 1000 * 1000

// ErrImageType marks a picture of a type the model does not take: refused before anything is sent.
var ErrImageType = errors.New("embed: the model does not take a picture of this type")

// ErrImageEmpty marks a picture of no bytes: refused before anything is sent.
var ErrImageEmpty = errors.New("embed: a picture of no bytes")

// ErrImageLarge marks one picture whose data URI alone is over the request's bound: the model would refuse it, and it
// is refused here without a round trip. The error names the bound, never the picture.
var ErrImageLarge = errors.New("embed: one picture is over the bound of a request")

// TakesImages says whether the model takes pictures, by the last segment of its name: the documented models of the
// v2 family wherever an OpenAI-compatible endpoint serves them — bare, or under a provider's prefix as the default
// is named (`perplexity/pplx-embed-v2-context-0.6b`).
func TakesImages(model string) bool {
	if i := strings.LastIndexByte(model, '/'); i >= 0 {
		model = model[i+1:]
	}
	return strings.HasPrefix(model, "pplx-embed-v2")
}

// TakesImageType says whether the model takes a picture of this media type.
func TakesImageType(mediaType string) bool {
	return mediaType == "image/jpeg" || mediaType == "image/png" || mediaType == "image/webp"
}

// Modalities is what the configured model takes, declared by its name: text, and pictures for a multimodal one.
func (p *OpenAI) Modalities() Modality {
	if TakesImages(p.cfg.Model) {
		return ModalityText | ModalityImage
	}
	return ModalityText
}

// imageInput is a picture of a request: the type and the data URI.
type imageInput struct {
	Type  string `json:"type"`
	Image string `json:"image"`
}

// imageRequest is a request of pictures: input_type is document, an image requires it. No encoding is named: the
// endpoints differ in what they take by name, and the answer is read by its shape (decodeShape).
type imageRequest struct {
	Model      string        `json:"model"`
	Input      []imageInput  `json:"input"`
	Dimensions int           `json:"dimensions"`
	InputType  string        `json:"input_type"`
	Provider   *providerPref `json:"provider,omitempty"`
}

// packedItem is one vector of an answer: an array of numbers or base64 of signed bytes, one a dimension, as it came.
type packedItem struct {
	Embedding json.RawMessage `json:"embedding"`
	Index     int             `json:"index"`
}

// packedResponse is an answer of the image path.
type packedResponse struct {
	Data  []packedItem `json:"data"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Usage *embeddingsUsage `json:"usage"`
}

// dataURI is a picture as the request carries it.
func dataURI(img Image) string {
	var b strings.Builder
	b.Grow(len("data:") + len(img.MediaType) + len(";base64,") + base64.StdEncoding.EncodedLen(len(img.Data)))
	b.WriteString("data:")
	b.WriteString(img.MediaType)
	b.WriteString(";base64,")
	enc := base64.NewEncoder(base64.StdEncoding, &b)
	_, _ = enc.Write(img.Data)
	_ = enc.Close()
	return b.String()
}

// imageBytes is how much of a request's bound one picture takes: its data URI, as it is sent.
func imageBytes(img Image) int {
	return len("data:") + len(img.MediaType) + len(";base64,") + base64.StdEncoding.EncodedLen(len(img.Data))
}

// ImageRequestBytes is how much of a request's bound a picture of size bytes takes once sent: its data URI's
// base64, as imageBytes counts it — for a row whose size is known before its bytes are read.
func ImageRequestBytes(size int64) int64 {
	if size < 0 {
		return 0
	}
	if size > 1<<30 {
		return ImageBatchBase64 + 1
	}
	return int64(len("data:image/webp;base64,")) + int64(base64.StdEncoding.EncodedLen(int(size)))
}

// checkImages refuses what the model does not take before anything is sent: a type, no bytes, one picture over the
// bound. The error names the picture's place in the batch.
func checkImages(images []Image) error {
	for i, img := range images {
		switch {
		case !TakesImageType(img.MediaType):
			return fmt.Errorf("%w: picture %d of %d", ErrImageType, i, len(images))
		case len(img.Data) == 0:
			return fmt.Errorf("%w: picture %d of %d", ErrImageEmpty, i, len(images))
		case imageBytes(img) > ImageBatchBase64:
			return fmt.Errorf("%w: picture %d of %d", ErrImageLarge, i, len(images))
		}
	}
	return nil
}

// imageBatchEnd is where the request starting at start ends: at most ImageBatch pictures whose data URIs together
// stay under ImageBatchBase64 — never fewer than one, each having passed checkImages.
func imageBatchEnd(images []Image, start int) int {
	end, size := start, 0
	for end < len(images) && end-start < ImageBatch {
		n := imageBytes(images[end])
		if end > start && size+n > ImageBatchBase64 {
			break
		}
		size += n
		end++
	}
	return end
}

// EmbedImage sends the pictures in batches under the model's bounds — its count and its bytes — and answers one vector
// per picture, in order, decoded from the answer's shape. A picture the model does not take is refused before anything
// is sent. A failing request is tried again as a text's is: three attempts on what can change, and a request that runs
// out of time has its batch split in halves, down to one picture.
func (p *OpenAI) EmbedImage(ctx context.Context, images []Image) ([][]float32, error) {
	if !TakesImages(p.cfg.Model) {
		return nil, ErrNoImage
	}
	if err := checkImages(images); err != nil {
		return nil, err
	}
	out := make([][]float32, 0, len(images))
	for start := 0; start < len(images); {
		end := imageBatchEnd(images, start)
		vecs, err := p.imageBatch(ctx, images[start:end])
		if err != nil {
			requests.With(outcomeFailed).Inc()
			return nil, fmt.Errorf("embed pictures %d..%d of %d with %s: %w", start, end, len(images), p.cfg.Model, err)
		}
		requests.With(outcomeStored).Inc()
		out = append(out, vecs...)
		start = end
	}
	return out, nil
}

// imageBatch embeds one batch of pictures within the time a request gets: a request that runs out of time has its
// batch split in halves, down to one picture, as the text's does (embedBatch).
func (p *OpenAI) imageBatch(ctx context.Context, batch []Image) ([][]float32, error) {
	vecs, err := p.imageRequest(ctx, batch)
	if err == nil || !ranOutOfTime(ctx, err, len(batch)) {
		return vecs, err
	}
	half := len(batch) / 2
	requests.With(outcomeSplit).Inc()
	first, err := p.imageBatch(ctx, batch[:half])
	if err != nil {
		return nil, err
	}
	second, err := p.imageBatch(ctx, batch[half:])
	if err != nil {
		return nil, err
	}
	return append(first, second...), nil
}

// imageRequest posts one batch of pictures and retries what can change; a timeout comes back at once for imageBatch to split.
func (p *OpenAI) imageRequest(ctx context.Context, batch []Image) ([][]float32, error) {
	req := imageRequest{Model: p.cfg.Model, Dimensions: p.cfg.Dim, InputType: "document"}
	for _, img := range batch {
		req.Input = append(req.Input, imageInput{Type: "image", Image: dataURI(img)})
	}
	if p.cfg.DataCollection != "" {
		req.Provider = &providerPref{DataCollection: p.cfg.DataCollection}
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("embeddings request: %w", err)
	}
	return p.withRetries(ctx, len(batch), func() ([][]float32, error) { return p.postImages(ctx, body, len(batch)) })
}

// postImages is one exchange of the image path, counted once it has returned: the answer is read by its shape.
func (p *OpenAI) postImages(ctx context.Context, body []byte, want int) ([][]float32, error) {
	// A dimension as a number in JSON takes more room than the byte of the packed encoding.
	limit := int64(want)*int64(p.cfg.Dim)*48 + 1<<16
	x, err := p.send(ctx, body, limit)
	if err != nil {
		p.report(Document, want, nil, err)
		return nil, err
	}
	var out packedResponse
	parseErr := json.Unmarshal(x.raw, &out)
	vecs, err := p.judgePacked(x, out, parseErr, want)
	p.report(Document, want, out.Usage, err)
	return vecs, err
}

// judgePacked reads an answer as judge reads one of floats: the status, an error in the answer, a count other than
// the pictures sent, then the vectors, each by its shape.
func (p *OpenAI) judgePacked(x *exchange, out packedResponse, parseErr error, want int) ([][]float32, error) {
	if parseErr != nil && x.status == http.StatusOK {
		return nil, errors.New("embeddings API answer does not parse")
	}
	if x.status != http.StatusOK {
		return nil, p.statusError(x)
	}
	if out.Error != nil {
		return nil, &statusError{status: x.status, message: "the answer carries an error"}
	}
	// A 200 with other than one vector a picture is a provider hiccup, not an answer: retryable.
	if len(out.Data) != want {
		return nil, &statusError{status: x.status, retryable: true,
			message: fmt.Sprintf("embeddings API returned %d vectors for %d pictures", len(out.Data), want)}
	}
	slices.SortFunc(out.Data, func(a, b packedItem) int { return a.Index - b.Index })
	vecs := make([][]float32, want)
	for i, d := range out.Data {
		// Sorted and of the count sent, an index other than its place is one outside 0..want−1 — given twice, or
		// never asked for.
		if d.Index != i {
			return nil, fmt.Errorf("embeddings API returned index %d for place %d", d.Index, i)
		}
		v, err := decodeShape(d.Embedding, p.cfg.Dim)
		if err != nil {
			return nil, err
		}
		vecs[i] = v
	}
	return vecs, nil
}

// decodeShape is one vector of an answer as the floats of dim dimensions, by the shape it came in: an array of
// numbers, as a text's vector comes — every element one, for a null decoded into floats is a zero stored as the
// vector's own —; or a text of base64 — base64_int8, one signed byte a dimension, cast as the
// documented model says (a scale common to the whole vector changes no cosine). Anything else, or another width than
// the configuration's, is refused by a message that carries neither: the answer's bytes are the provider's and may
// echo what was sent.
func decodeShape(raw json.RawMessage, dim int) ([]float32, error) {
	if len(raw) > 0 && raw[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, errors.New("embeddings API answer does not parse")
		}
		if len(items) != dim {
			return nil, fmt.Errorf("embeddings API returned %d dimensions, want %d (is `dimensions` supported by the model?)", len(items), dim)
		}
		v := make([]float32, len(items))
		for i, item := range items {
			// Every element a number, read as one: decoded into floats whole, a null is a zero of the vector's own.
			if len(item) == 0 || (item[0] != '-' && (item[0] < '0' || item[0] > '9')) {
				return nil, errors.New("embeddings API answer does not parse")
			}
			f, err := strconv.ParseFloat(string(item), 32)
			if err != nil {
				return nil, errors.New("embeddings API answer does not parse")
			}
			v[i] = float32(f)
		}
		return v, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, errors.New("embeddings API answer does not parse")
	}
	return decodeInt8(s, dim)
}

// decodeInt8 is a base64_int8 vector as the floats of dim dimensions.
func decodeInt8(s string, dim int) ([]float32, error) {
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, errors.New("embeddings API answer does not parse")
	}
	if len(raw) != dim {
		return nil, fmt.Errorf("embeddings API returned %d dimensions, want %d (is `dimensions` supported by the model?)", len(raw), dim)
	}
	v := make([]float32, dim)
	for i, b := range raw {
		v[i] = float32(int8(b)) //nolint:gosec // G115: a byte to an int8 is the encoding's own cast
	}
	return v, nil
}
