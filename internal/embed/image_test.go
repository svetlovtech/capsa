package embed

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// imageAPI stubs a multimodal /embeddings endpoint: every picture of a request comes back as a packed vector
// (base64_int8) whose first bytes are the picture's place in the request, 1 and −1. Every body is kept as it came.
// The script maps a call number to a status code; 0 = 200.
func imageAPI(t *testing.T, script map[int]int) (*OpenAI, *[]map[string]any, *atomic.Int32) {
	t.Helper()
	bodies := &[]map[string]any{}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(calls.Add(1))
		if status := script[n]; status != 0 {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"message":"boom"}}`))
			return
		}
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		var body map[string]any
		assert.NoError(t, json.Unmarshal(raw, &body))
		*bodies = append(*bodies, body)
		var req struct {
			Input []struct {
				Image string `json:"image"`
			} `json:"input"`
		}
		assert.NoError(t, json.Unmarshal(raw, &req))
		data := make([]map[string]any, 0, len(req.Input))
		// Answered out of order, last first: the client sorts by index.
		for i := range slices.Backward(req.Input) {
			data = append(data, map[string]any{"index": i, "embedding": packed(t, i, 8)})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "usage": map[string]int{"prompt_tokens": 7, "total_tokens": 7}})
	}))
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL + "/v1", APIKey: "k", Model: "pplx-embed-v2-context-0.6b", Dim: 8, InputType: true, DocPrefix: "D:"})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	return p, bodies, &calls
}

// packed is a vector of dim dimensions as base64_int8: the place, then 1 and −1, then zeros.
func packed(t *testing.T, place, dim int) string {
	t.Helper()
	raw := make([]byte, dim)
	raw[0] = byte(place)
	if dim > 2 {
		raw[1], raw[2] = 1, 0xff
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func picture(n int) Image {
	return Image{MediaType: "image/png", Data: []byte(strings.Repeat("p", n))}
}

func TestOpenAIDeclaresImagesByTheModel(t *testing.T) {
	_, _, _ = imageAPI(t, nil)
	for _, tc := range []struct {
		model string
		want  Modality
	}{
		{"pplx-embed-v2-context-0.6b", ModalityText | ModalityImage},
		{"pplx-embed-v2-context-9b", ModalityText | ModalityImage},
		{"perplexity/pplx-embed-v2-context-0.6b", ModalityText | ModalityImage},
		{"some-router/perplexity/pplx-embed-v2-context-9b", ModalityText | ModalityImage},
		{"pplx-embed-v1-4b", ModalityText},
		{"perplexity/pplx-embed-v1-4b", ModalityText},
		{"bge-m3", ModalityText},
	} {
		p, err := NewOpenAI(&OpenAIConfig{BaseURL: urlX, Model: tc.model, Dim: 8})
		require.NoError(t, err)
		assert.Equal(t, tc.want, p.Modalities(), tc.model)
		_, ok := ImageEmbedderOf(p)
		assert.Equal(t, tc.want.Has(ModalityImage), ok, tc.model)
	}
	assert.Equal(t, "text,image", (ModalityText | ModalityImage).String())
	assert.Equal(t, "text", ModalityText.String())
}

func TestOpenAIEmbedImageSendsTheDataURIAndDecodesThePackedAnswer(t *testing.T) {
	p, bodies, _ := imageAPI(t, nil)
	vecs, err := p.EmbedImage(context.Background(), []Image{{MediaType: "image/png", Data: []byte("abc")}, {MediaType: "image/webp", Data: []byte("de")}})
	require.NoError(t, err)
	require.Len(t, vecs, 2)
	// The answer comes out of order: the client sorts by index and decodes one signed byte a dimension.
	assert.Equal(t, []float32{0, 1, -1, 0, 0, 0, 0, 0}, vecs[0])
	assert.Equal(t, []float32{1, 1, -1, 0, 0, 0, 0, 0}, vecs[1])
	require.Len(t, *bodies, 1)
	body := (*bodies)[0]
	assert.Equal(t, "pplx-embed-v2-context-0.6b", body["model"])
	assert.Equal(t, "document", body["input_type"], "an image requires document, whatever the text path sends")
	// No encoding is named: the endpoints differ in what they take by name, and the answer is read by its shape.
	assert.NotContains(t, body, "encoding_format")
	assert.InDelta(t, float64(8), body["dimensions"], 1e-9)
	assert.NotContains(t, body, "provider")
	input, ok := body["input"].([]any)
	require.True(t, ok)
	require.Len(t, input, 2)
	assert.Equal(t, map[string]any{"type": "image", "image": "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("abc"))}, input[0])
	assert.Equal(t, map[string]any{"type": "image", "image": "data:image/webp;base64," + base64.StdEncoding.EncodeToString([]byte("de"))}, input[1])
	// No prefix of the text path reaches a picture, and the document's kind is what the call is counted as.
	assert.Equal(t, "text,image", p.Modalities().String())
}

func TestOpenAIEmbedImageSendsInputTypeDocumentWithoutTheTextSetting(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		assert.Contains(t, string(raw), `"input_type":"document"`)
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":"` + packed(t, 0, 8) + `"}]}`))
	}))
	t.Cleanup(srv.Close)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "pplx-embed-v2-context-9b", Dim: 8, InputType: false})
	require.NoError(t, err)
	_, err = p.EmbedImage(context.Background(), []Image{picture(3)})
	assert.NoError(t, err)
}

func TestOpenAIEmbedImageRefusesAnIndexOutsideTheBatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"index":5,"embedding":"` + packed(t, 5, 8) + `"}]}`))
	}))
	t.Cleanup(srv.Close)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "pplx-embed-v2-context-9b", Dim: 8})
	require.NoError(t, err)
	_, err = p.EmbedImage(context.Background(), []Image{picture(3)})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "index 5 for place 0")
}

func TestOpenAIEmbedImageIsBoundedByCountAndBytes(t *testing.T) {
	p, bodies, _ := imageAPI(t, nil)
	// 97 pictures: two requests, the second of one.
	images := make([]Image, 97)
	for i := range images {
		images[i] = picture(10)
	}
	vecs, err := p.EmbedImage(context.Background(), images)
	require.NoError(t, err)
	require.Len(t, vecs, 97)
	require.Len(t, *bodies, 2)
	assert.Len(t, (*bodies)[0]["input"], ImageBatch)
	assert.Len(t, (*bodies)[1]["input"], 1)
	// The byte bound: a picture of 6,000,000 bytes is 8,000,022 bytes of the request — two under the bound, the third alone.
	*bodies = nil
	big := make([]Image, 3)
	for i := range big {
		big[i] = Image{MediaType: "image/png", Data: make([]byte, 6_000_000)}
		require.Equal(t, 8_000_022, imageBytes(big[i]))
	}
	vecs, err = p.EmbedImage(context.Background(), big)
	require.NoError(t, err)
	require.Len(t, vecs, 3)
	require.Len(t, *bodies, 2, "two under the bound, then the third alone")
	assert.Len(t, (*bodies)[0]["input"], 2)
	assert.Len(t, (*bodies)[1]["input"], 1)
	// The bound is cut by the function alone, without a request: 96 of a few bytes, and a whole bound's worth.
	many := make([]Image, 200)
	for i := range many {
		many[i] = picture(3)
	}
	assert.Equal(t, ImageBatch, imageBatchEnd(many, 0))
	tenMB := make([]Image, 4)
	for i := range tenMB {
		tenMB[i] = Image{MediaType: "image/png", Data: make([]byte, 7_500_000)}
	}
	assert.Equal(t, 1, imageBatchEnd(tenMB, 0), "one of 10 MB alone: the second would pass the bound")
	assert.Equal(t, 4, imageBatchEnd(tenMB, 3), "the last picture is its own request's")
}

func TestOpenAIEmbedImageRefusesBeforeSending(t *testing.T) {
	p, _, calls := imageAPI(t, nil)
	ctx := context.Background()
	_, err := p.EmbedImage(ctx, []Image{{MediaType: "image/gif", Data: []byte("a")}})
	assert.ErrorIs(t, err, ErrImageType)
	_, err = p.EmbedImage(ctx, []Image{picture(0)})
	assert.ErrorIs(t, err, ErrImageEmpty)
	_, err = p.EmbedImage(ctx, []Image{picture(ImageBatchBase64)})
	assert.ErrorIs(t, err, ErrImageLarge)
	assert.Equal(t, "embed: one picture is over the bound of a request: picture 0 of 1", err.Error(), "the place and the bound, never the bytes")
	_, err = p.EmbedImage(ctx, nil)
	assert.NoError(t, err)
	assert.Equal(t, int32(0), calls.Load(), "nothing was sent for a refusal")
	// A model without the capability answers ErrNoImage and sends nothing.
	text, err := NewOpenAI(&OpenAIConfig{BaseURL: urlX, Model: "bge-m3", Dim: 8})
	require.NoError(t, err)
	_, err = text.EmbedImage(ctx, []Image{picture(3)})
	assert.ErrorIs(t, err, ErrNoImage)
}

func TestOpenAIEmbedImageRetriesAndFallsBackAsTheTextDoes(t *testing.T) {
	p, _, calls := imageAPI(t, map[int]int{1: 500})
	vecs, err := p.EmbedImage(context.Background(), []Image{picture(3)})
	require.NoError(t, err)
	require.Len(t, vecs, 1)
	assert.Equal(t, int32(2), calls.Load(), "a server error is tried again")
	// A client error is final: not retried.
	p, _, calls = imageAPI(t, map[int]int{1: 400})
	_, err = p.EmbedImage(context.Background(), []Image{picture(3)})
	require.Error(t, err)
	assert.Equal(t, int32(1), calls.Load())
	// A 200 with fewer vectors than pictures is retryable.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	t.Cleanup(srv.Close)
	p, err = NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "pplx-embed-v2-context-0.6b", Dim: 8, Attempts: 2})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	_, err = p.EmbedImage(context.Background(), []Image{picture(3), picture(4)})
	require.Error(t, err)
	assert.True(t, Retryable(err))
}

func TestOpenAISplitsAnImageBatchThatRunsOutOfTime(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Input []map[string]any `json:"input"`
		}
		_ = json.Unmarshal(raw, &req)
		calls.Add(1)
		if len(req.Input) > 1 {
			// The batch is held until the client gives the request up, and nothing is written before: the client's
			// deadline decides, never the scheduling. A transport uses a response that races the close of a request's
			// context, so a stand answering at a time of its own has its answer read by a client stalled past its deadline.
			<-r.Context().Done()
			return
		}
		data := []map[string]any{{"index": 0, "embedding": packed(t, 0, 8)}}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	// The deadline is 150 ms: a stall of a tenth of a second on a runner must not cut a single picture's exchange,
	// while a batch is still cut by it and split (the stand holds a batch until the client gives it up).
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "pplx-embed-v2-context-0.6b", Dim: 8, Timeout: 150 * time.Millisecond, Attempts: 1})
	require.NoError(t, err)
	p.backoff = time.Millisecond
	vecs, err := p.EmbedImage(context.Background(), []Image{picture(3), picture(3), picture(3), picture(3)})
	require.NoError(t, err)
	require.Len(t, vecs, 4)
	assert.GreaterOrEqual(t, calls.Load(), int32(6), "four alone after the splits")
}

// TestOpenAIEmbedImageReadsTheAnswerByItsShape: a request names no encoding, so an endpoint answers in its own
// default — an array of numbers where only float and base64 are taken by name, base64_int8 where that is the
// default — and each is the same vector; an answer of neither shape is refused by a message that echoes nothing.
func TestOpenAIEmbedImageReadsTheAnswerByItsShape(t *testing.T) {
	for _, tc := range []struct {
		name string
		ans  string
		want []float32
	}{
		{"an array of numbers", `[0.5,1,-1,0]`, []float32{0.5, 1, -1, 0}},
		{"base64 of signed bytes", `"` + base64.StdEncoding.EncodeToString([]byte{0, 1, 0xff, 0}) + `"`, []float32{0, 1, -1, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				assert.NotContains(t, string(raw), "encoding_format")
				_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":` + tc.ans + `}]}`))
			}))
			t.Cleanup(srv.Close)
			p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "pplx-embed-v2-context-0.6b", Dim: 4})
			require.NoError(t, err)
			p.backoff = time.Millisecond
			vecs, err := p.EmbedImage(context.Background(), []Image{picture(3)})
			require.NoError(t, err)
			assert.Equal(t, [][]float32{tc.want}, vecs)
		})
	}
	for _, tc := range []struct {
		name string
		ans  string
	}{
		{"a number", `7`},
		{"a text that is not base64", `"secret-bytes-of-the-answer"`},
		{"another width", `[1, 2, 3]`},
		{"an array with a null", `[0.5,null,-1,0]`},
		{"a text where a number belongs", `["0.5",1,-1,0]`},
		{"an array where a number belongs", `[[1],1,-1,0]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":` + tc.ans + `}]}`))
			}))
			t.Cleanup(srv.Close)
			p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "pplx-embed-v2-context-0.6b", Dim: 4})
			require.NoError(t, err)
			p.backoff = time.Millisecond
			_, err = p.EmbedImage(context.Background(), []Image{picture(3)})
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "secret-bytes")
		})
	}
}

func TestDecodeInt8RefusesWhatIsNotTheEncoding(t *testing.T) {
	v, err := decodeInt8(packed(t, 0, 4), 4)
	require.NoError(t, err)
	assert.Equal(t, []float32{0, 1, -1, 0}, v)
	_, err = decodeInt8("not base64!", 4)
	assert.ErrorContains(t, err, msgDoesNotParse)
	_, err = decodeInt8(packed(t, 0, 4), 8)
	assert.ErrorContains(t, err, "4 dimensions, want 8")
	assert.NotContains(t, err.Error(), "AAAA", "the answer's bytes never reach a message")
}

// TestInt8Figure measures, on this host and by a fixed seed, what the packed encoding costs against the floats: the
// vectors are unit, quantised one signed byte a dimension as round(x·127), and read back as the client reads them.
// The figures are logged, not asserted beyond their bounds: they are the report's, with the day beside.
func TestInt8Figure(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 20261221))
	const n, dim = 1024, 1024
	var minCos, maxErr, sumCos float64
	minCos = 1
	for range n {
		x := make([]float32, dim)
		var norm float64
		for j := range x {
			x[j] = float32(rng.NormFloat64())
			norm += float64(x[j]) * float64(x[j])
		}
		for j := range x {
			x[j] /= float32(math.Sqrt(norm))
		}
		raw := make([]byte, dim)
		for j, v := range x {
			raw[j] = byte(int8(math.Round(math.Max(-1, math.Min(1, float64(v))) * 127)))
		}
		y, err := decodeInt8(base64.StdEncoding.EncodeToString(raw), dim)
		require.NoError(t, err)
		var dot, yy float64
		for j := range x {
			dot += float64(x[j]) * float64(y[j])
			yy += float64(y[j]) * float64(y[j])
			maxErr = math.Max(maxErr, math.Abs(float64(x[j])-float64(y[j])/127))
		}
		cos := dot / math.Sqrt(yy)
		minCos = math.Min(minCos, cos)
		sumCos += cos
	}
	t.Logf("int8 against float32: %d unit vectors of %d dimensions (PCG seed 7/20261221): cosine min %.6f, mean %.6f; max |x - q/127| %.6f",
		n, dim, minCos, sumCos/n, maxErr)
	assert.Greater(t, minCos, 0.99)
	assert.Less(t, maxErr, 0.01)
}

// BenchmarkEmbedImage8x1MB is the time of a batch of eight pictures of one megabyte through the client and back from
// a loopback server — the base64, the JSON and the decoding, no model. Run by hand: the figure is the report's.
func BenchmarkEmbedImage8x1MB(b *testing.B) {
	images := make([]Image, 8)
	for i := range images {
		images[i] = Image{MediaType: "image/png", Data: make([]byte, 1<<20)}
		for j := range images[i].Data {
			images[i].Data[j] = byte(j * 7)
		}
	}
	var raw [1024]byte
	for i := range raw {
		raw[i] = byte(i)
	}
	vec := base64.StdEncoding.EncodeToString(raw[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		data := make([]map[string]any, 8)
		for i := range data {
			data[i] = map[string]any{"index": i, "embedding": vec}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	b.Cleanup(srv.Close)
	p, err := NewOpenAI(&OpenAIConfig{BaseURL: srv.URL, Model: "pplx-embed-v2-context-0.6b", Dim: 1024})
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(8 << 20)
	b.ResetTimer()
	for range b.N {
		if _, err := p.EmbedImage(context.Background(), images); err != nil {
			b.Fatal(err)
		}
	}
}
