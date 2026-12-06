package opml

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"

	"golang.org/x/net/html/charset"
)

// deeply nested <outline> would recurse through both the xml decoder and
// buildFolder; a stack overflow is unrecoverable, so cap the depth up front
const maxOutlineDepth = 64

func checkOutlineDepth(data []byte) error {
	depth := 0
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Strict = false
	decoder.CharsetReader = charset.NewReaderLabel
	for {
		tok, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			if tok.Name.Local == "outline" {
				depth++
				if depth > maxOutlineDepth {
					return fmt.Errorf("outline nesting deeper than %d levels", maxOutlineDepth)
				}
			}
		case xml.EndElement:
			if tok.Name.Local == "outline" {
				depth--
			}
		}
	}
}

type opml struct {
	XMLName  xml.Name  `xml:"opml"`
	Outlines []outline `xml:"body>outline"`
}

type outline struct {
	Type     string    `xml:"type,attr,omitempty"`
	Title    string    `xml:"text,attr"`
	Title2   string    `xml:"title,attr,omitempty"`
	FeedUrl  string    `xml:"xmlUrl,attr,omitempty"`
	SiteUrl  string    `xml:"htmlUrl,attr,omitempty"`
	Outlines []outline `xml:"outline,omitempty"`
}

func buildFolder(title string, outlines []outline) Folder {
	folder := Folder{Title: title}
	for _, outline := range outlines {
		if outline.Type == "rss" || outline.FeedUrl != "" {
			folder.Feeds = append(folder.Feeds, Feed{
				Title:   outline.Title,
				FeedUrl: outline.FeedUrl,
				SiteUrl: outline.SiteUrl,
			})
		} else {
			title := outline.Title
			if title == "" {
				title = outline.Title2
			}
			subfolder := buildFolder(title, outline.Outlines)
			folder.Folders = append(folder.Folders, subfolder)
		}
	}
	return folder
}

func Parse(r io.Reader) (Folder, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return Folder{}, err
	}
	if err := checkOutlineDepth(data); err != nil {
		return Folder{}, err
	}

	val := new(opml)
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Entity = xml.HTMLEntity
	decoder.Strict = false
	decoder.CharsetReader = charset.NewReaderLabel

	err = decoder.Decode(&val)
	if err != nil {
		return Folder{}, err
	}
	return buildFolder("", val.Outlines), nil
}
