package services

import (
	"context"
	"errors"

	"code-base-golang/internal/dtos"
)

var (
	// ErrMediaAccessDenied indicates access to the remote media was denied or requires authentication.
	ErrMediaAccessDenied = errors.New("media resource access denied or private")
	// ErrUnsupportedMedia indicates the extracted media is of an unsupported format or type.
	ErrUnsupportedMedia = errors.New("unsupported media format for audio extraction")
)

// CompositeMediaLinkExtractor chains multiple MediaLinkExtractor implementations
// and routes method calls to the first extractor matching the URL pattern.
type CompositeMediaLinkExtractor struct {
	extractors []MediaLinkExtractor
}

// NewCompositeMediaLinkExtractor initializes a composite extractor from ordered delegates.
func NewCompositeMediaLinkExtractor(extractors []MediaLinkExtractor) *CompositeMediaLinkExtractor {
	var valid []MediaLinkExtractor
	for _, ext := range extractors {
		if ext != nil {
			valid = append(valid, ext)
		}
	}
	return &CompositeMediaLinkExtractor{extractors: valid}
}

func (c *CompositeMediaLinkExtractor) findExtractor(rawURL string) MediaLinkExtractor {
	for _, ext := range c.extractors {
		if ext.Supports(rawURL) {
			return ext
		}
	}
	return nil
}

// Supports returns true if any registered delegate supports rawURL.
func (c *CompositeMediaLinkExtractor) Supports(rawURL string) bool {
	return c.findExtractor(rawURL) != nil
}

// ExtractID extracts the resource identifier from rawURL using the matching delegate.
func (c *CompositeMediaLinkExtractor) ExtractID(rawURL string) (string, error) {
	if ext := c.findExtractor(rawURL); ext != nil {
		return ext.ExtractID(rawURL)
	}
	return "", ErrInvalidMediaURL
}

// NormalizeURL converts rawURL to its canonical representation using the matching delegate.
func (c *CompositeMediaLinkExtractor) NormalizeURL(rawURL string) (string, error) {
	if ext := c.findExtractor(rawURL); ext != nil {
		return ext.NormalizeURL(rawURL)
	}
	return "", ErrInvalidMediaURL
}

// FetchMetadata retrieves metadata from rawURL using the matching delegate.
func (c *CompositeMediaLinkExtractor) FetchMetadata(ctx context.Context, rawURL string) (*dtos.MediaMetadata, error) {
	if ext := c.findExtractor(rawURL); ext != nil {
		return ext.FetchMetadata(ctx, rawURL)
	}
	return nil, ErrInvalidMediaURL
}

// ExtractAudio extracts an audio stream from rawURL using the matching delegate.
func (c *CompositeMediaLinkExtractor) ExtractAudio(ctx context.Context, rawURL string) (*dtos.ExtractedAudio, error) {
	if ext := c.findExtractor(rawURL); ext != nil {
		return ext.ExtractAudio(ctx, rawURL)
	}
	return nil, ErrInvalidMediaURL
}

// ExtractMedia extracts both audio and local video keyframes from rawURL using the matching
// delegate. If the delegate does not implement VideoMediaLinkExtractor, it gracefully falls
// back to ExtractAudio.
func (c *CompositeMediaLinkExtractor) ExtractMedia(ctx context.Context, rawURL string, opts dtos.KeyframeExtractionOptions) (*dtos.ExtractedMedia, error) {
	ext := c.findExtractor(rawURL)
	if ext == nil {
		return nil, ErrInvalidMediaURL
	}
	if videoExt, ok := ext.(VideoMediaLinkExtractor); ok {
		return videoExt.ExtractMedia(ctx, rawURL, opts)
	}
	audio, err := ext.ExtractAudio(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	return &dtos.ExtractedMedia{Audio: audio}, nil
}

var _ VideoMediaLinkExtractor = (*CompositeMediaLinkExtractor)(nil)
