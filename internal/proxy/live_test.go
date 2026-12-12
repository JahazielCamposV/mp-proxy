package proxy

import (
	"fmt"
	"os"
	"reflect"
	"sync"
	"testing"

	"github.com/JahazielCamposV/mp-proxy/internal/ca"
	"github.com/JahazielCamposV/mp-proxy/internal/config"
)

func TestSetSitesSkipsReissueWhenConstraintsUnchanged(t *testing.T) {
	p := newTestProxy(t, config.Config{All: true})
	cached, err := p.ca.CertFor("www.sitio.com")
	if err != nil {
		t.Fatal(err)
	}
	before := p.ca.Cert()
	// Toggling an exclusion with All on does not change what the CA may sign.
	out, err := p.SetSites(config.Sites{All: true, Exclude: []string{"bank.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.Exclude, []string{"bank.com"}) {
		t.Fatalf("out = %+v", out)
	}
	if p.ca.Cert() != before {
		t.Error("the CA was reissued although its constraints did not change")
	}
	if again, _ := p.ca.CertFor("www.sitio.com"); again != cached {
		t.Error("the certificate cache was dropped")
	}
	if p.Intercepts("bank.com") {
		t.Error("the exclusion must apply")
	}
	if _, err := p.SetSites(config.Sites{All: false, Filter: []string{"sitio.com"}}); err != nil {
		t.Fatal(err)
	}
	if p.ca.Cert() == before || !reflect.DeepEqual(p.ca.Cert().PermittedDNSDomains, []string{"sitio.com"}) {
		t.Errorf("the CA must be constrained to the filter: %v", p.ca.Cert().PermittedDNSDomains)
	}
}

func TestConcurrentConfigWritesStayConsistent(t *testing.T) {
	for round := 0; round < 5; round++ {
		p := newTestProxy(t, config.Config{All: true})
		var wg sync.WaitGroup
		for i := 0; i < 12; i++ {
			wg.Add(2)
			go func(i int) {
				defer wg.Done()
				p.SetSites(config.Sites{Filter: []string{fmt.Sprintf("s%d.com", i)}})
			}(i)
			go func(i int) {
				defer wg.Done()
				p.SetRules([]config.Rule{{From: fmt.Sprintf("https://s%d.com/*", i), To: "http://localhost/*"}})
			}(i)
		}
		wg.Wait()

		b, err := os.ReadFile(p.cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		onDisk, err := config.Parse(b)
		if err != nil {
			t.Fatal(err)
		}
		sc := p.Sites()
		if !reflect.DeepEqual(onDisk.Filter, sc.Filter) || onDisk.All != sc.All {
			t.Fatalf("round %d: file has %+v, memory has %+v", round, onDisk, sc)
		}
		if !reflect.DeepEqual(onDisk.Rules, p.Rules()) {
			t.Fatalf("round %d: rules on disk %v, in memory %v", round, onDisk.Rules, p.Rules())
		}
		if got := p.ca.Cert().PermittedDNSDomains; !reflect.DeepEqual(got, ca.Constraints(sc.All, sc.Filter)) {
			t.Fatalf("round %d: CA constrained to %v, filter is %v", round, got, sc.Filter)
		}
	}
}

func TestSetSitesAcceptsIPInExclude(t *testing.T) {
	p := newTestProxy(t, config.Config{All: true})
	for _, ip := range []string{"127.0.0.1", "10.0.0.5:8443", "::1", "[::1]:8080"} {
		if _, err := p.SetSites(config.Sites{All: true, Exclude: []string{ip}}); err != nil {
			t.Fatalf("exclude %q: %v", ip, err)
		}
	}
	out, err := p.SetSites(config.Sites{All: true, Exclude: []string{"127.0.0.1:18080"}})
	if err != nil || len(out.Exclude) != 1 || out.Exclude[0] != "127.0.0.1" {
		t.Fatalf("out = %+v, err = %v", out, err)
	}
	if p.Intercepts("127.0.0.1:18080") {
		t.Error("an excluded IP must stop being intercepted")
	}
	if !p.Intercepts("10.0.0.9") {
		t.Error("other hosts stay intercepted")
	}
}

func TestSetSitesStillRejectsIPInFilter(t *testing.T) {
	p := newTestProxy(t, config.Config{All: true})
	for _, ip := range []string{"127.0.0.1", "::1", "[::1]"} {
		if _, err := p.SetSites(config.Sites{Filter: []string{ip}}); err == nil {
			t.Errorf("filter %q must be rejected: the CA name constraints are DNS names", ip)
		}
	}
}
