package psn

import (
	"fmt"
	"testing"
)

func TestTitleNamesFromSonyMetadata(t *testing.T) {
	for _, platform := range []struct {
		mode, id string
		parse    func([]byte, string) (*Title, error)
	}{
		{"ps3", "BCUS98114", parsePS3VerXML},
		{"ps4", "CUSA00900", parsePS4VerXML},
		{"ps_vita", "PCSE00011", parseVitaVerXML},
	} {
		for _, element := range []string{"TITLE", "title"} {
			t.Run(platform.mode+"/"+element, func(t *testing.T) {
				body := fmt.Sprintf(`<titlepatch titleid="%s"><tag>
                <package version="01.00" url="https://sony.test/first.pkg"/>
                <package version="01.01" url="https://sony.test/second.pkg"><paramsfo><%s>  Game
 Name  </%s></paramsfo></package>
                </tag></titlepatch>`, platform.id, element, element)
				title, err := platform.parse([]byte(body), platform.id)
				if err != nil || title.Name != "Game Name" || len(title.Updates) != 2 {
					t.Fatalf("title = %+v, error = %v", title, err)
				}
			})
		}
	}
}
