package worker

import (
	"fmt"
	"io"
	"log"
	"net/http"

	"github.com/nkanaev/yarr/src/content/readability"
	"github.com/nkanaev/yarr/src/content/sanitizer"
	"github.com/nkanaev/yarr/src/storage/model"
	"golang.org/x/net/html/charset"
)

// scrapeItemsLimit bounds how many items get scraped per pass, so a large
// backlog can't turn one refresh into an unbounded crawl.
const scrapeItemsLimit = 200

// scrapeItems fetches full page content for items that only have a title
// (content empty) and writes the extracted text back. Must run after the
// items are stored, so their ids exist.
func (w *Worker) scrapeItems(feed model.Feed) {
	if !feed.ScrapeContent {
		return
	}
	items := w.db.ListItems(model.ItemFilter{FeedID: &feed.Id}, scrapeItemsLimit, true, true)
	for _, item := range items {
		if item.Link == "" || item.Content != "" {
			continue
		}
		content, err := w.scrapeItemContent(item.Link)
		if err != nil {
			log.Printf("failed to scrape %s: %s", item.Link, err)
			continue
		}
		w.db.UpdateItem(item.Id, model.UpdateItemParams{Content: &content})
	}
}

func (w *Worker) scrapeItemContent(link string) (string, error) {
	res, err := w.client.Get(link)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", fmt.Errorf("status code %d", res.StatusCode)
	}

	var body io.Reader = http.MaxBytesReader(nil, res.Body, maxBodySize)
	if cs := getCharset(res); cs != "" {
		if r, err := charset.NewReaderLabel(cs, body); err == nil {
			body = r
		}
	}

	content, err := readability.ExtractContent(body)
	if err != nil {
		return "", err
	}
	return sanitizer.Sanitize(link, content), nil
}
