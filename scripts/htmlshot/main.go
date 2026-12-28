// Command htmlshot renders an HTML file in the system's web view and writes its picture, for the
// screenshots and the tour video of the HTML view (see showHTMLPicture in internal/nativeui):
//
//	go run ./scripts/htmlshot <in.html> <out.png> <width>
//
// The page runs no script of its own and is as tall as its document.
package main

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/egoist/mygo"
)

const baseURL = "https://reader.mailcove.invalid/"

func main() {
	if len(os.Args) != 4 {
		fail(fmt.Errorf("usage: htmlshot <in.html> <out.png> <width>"))
	}
	doc, err := os.ReadFile(os.Args[1])
	if err != nil {
		fail(err)
	}
	width, err := strconv.Atoi(os.Args[3])
	if err != nil {
		fail(err)
	}
	time.AfterFunc(40*time.Second, func() { fail(fmt.Errorf("no picture after 40 seconds")) })

	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(mygo.WindowOptions{
			Width: width, Height: 600, Frameless: true, Hidden: true, BackgroundColor: "#ffffff",
			Page: mygo.PageOptions{Untrusted: true, Session: mygo.NewEphemeralSession()},
		})
		w.Page().OnDidFinishLoad(func() {
			go func() {
				h, err := w.Page().Eval(`Math.ceil(document.querySelector(".mc-html-root").getBoundingClientRect().bottom)`)
				if err != nil {
					fail(err)
				}
				height, ok := h.(float64)
				if !ok || height < 1 {
					fail(fmt.Errorf("height of the page: %v", h))
				}
				w.SetContentSize(width, int(height))
				time.Sleep(500 * time.Millisecond) // laid out again
				png, err := w.CapturePage()
				if err == nil {
					err = os.WriteFile(os.Args[2], png, 0o600)
				}
				if err != nil {
					fail(err)
				}
				os.Exit(0)
			}()
		})
		w.Page().LoadHTML(string(doc), baseURL)
	})
	if err := mygo.App.Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "htmlshot:", err)
	os.Exit(1)
}
