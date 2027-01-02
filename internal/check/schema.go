package check

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zoolcoder/findable/internal/config"
	"github.com/zoolcoder/findable/internal/site"
)

// now is the clock JobPosting expiry is judged by; tests replace it.
var now = time.Now

// localTypes are the schema.org LocalBusiness subtypes a site is likely to
// use; orgTypes adds the plain organisations.
var (
	localTypes = []string{"LocalBusiness", "EmploymentAgency", "ProfessionalService", "Store", "FinancialService",
		"LegalService", "MedicalBusiness", "FoodEstablishment", "Restaurant", "AutomotiveBusiness", "LodgingBusiness",
		"HomeAndConstructionBusiness", "TravelAgency", "RealEstateAgent",
		"AnimalShelter", "ChildCare", "DryCleaningOrLaundry", "EmergencyService", "EntertainmentBusiness",
		"GovernmentOffice", "HealthAndBeautyBusiness", "InternetCafe", "Library", "RadioStation", "RecyclingCenter",
		"SelfStorage", "ShoppingCenter", "SportsActivityLocation", "TelevisionStation", "TouristInformationCenter",
		// AutomotiveBusiness
		"AutoBodyShop", "AutoDealer", "AutoPartsStore", "AutoRental", "AutoRepair", "AutoWash", "GasStation",
		"MotorcycleDealer", "MotorcycleRepair",
		// FinancialService and LegalService
		"AccountingService", "BankOrCreditUnion", "InsuranceAgency", "Attorney", "Notary",
		// FoodEstablishment
		"Bakery", "BarOrPub", "Brewery", "CafeOrCoffeeShop", "FastFoodRestaurant", "IceCreamShop", "Winery",
		// HealthAndBeautyBusiness and SportsActivityLocation
		"BeautySalon", "DaySpa", "HairSalon", "HealthClub", "NailSalon", "TattooParlor", "ExerciseGym", "SportsClub",
		// HomeAndConstructionBusiness
		"Electrician", "GeneralContractor", "HVACBusiness", "HousePainter", "Locksmith", "MovingCompany", "Plumber",
		"RoofingContractor",
		// LodgingBusiness
		"BedAndBreakfast", "Campground", "Hostel", "Hotel", "Motel", "Resort", "VacationRental",
		// MedicalBusiness
		"Dentist", "MedicalClinic", "Optician", "Pharmacy", "Physician", "VeterinaryCare",
		// Store
		"BikeStore", "BookStore", "ClothingStore", "ComputerStore", "ConvenienceStore", "DepartmentStore",
		"ElectronicsStore", "Florist", "FurnitureStore", "GardenStore", "GroceryStore", "HardwareStore", "HobbyShop",
		"HomeGoodsStore", "JewelryStore", "LiquorStore", "MobilePhoneStore", "PetStore", "ShoeStore",
		"SportingGoodsStore", "ToyStore", "WholesaleStore"}
	orgTypes = append([]string{"Organization", "Corporation", "NGO", "EducationalOrganization", "OnlineBusiness",
		"OnlineStore", "GovernmentOrganization", "MedicalOrganization", "NewsMediaOrganization", "ResearchOrganization",
		"SportsOrganization", "CollegeOrUniversity", "School"}, localTypes...)
)

// node is one top-level JSON-LD object.
type node map[string]any

func (n node) types() []string {
	switch t := n["@type"].(type) {
	case string:
		return []string{t}
	case []any:
		var out []string
		for _, v := range t {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func (n node) is(want string) bool {
	return slices.ContainsFunc(n.types(), func(have string) bool {
		switch want {
		case "LocalBusiness":
			return slices.Contains(localTypes, have)
		case "Organization":
			return slices.Contains(orgTypes, have)
		case "Article":
			return slices.Contains(articleTypes, have)
		}
		return have == want
	})
}

func (n node) has(key string) bool {
	switch v := n[key].(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(v) != ""
	case []any:
		return len(v) > 0
	}
	return true
}

func (n node) str(key string) string {
	s, _ := n[key].(string)
	return strings.TrimSpace(s)
}

// nodes flattens the page's JSON-LD: arrays and @graph become one list.
func nodes(raws []json.RawMessage) []node {
	return collect(raws, false)
}

// nested is nodes plus every typed node inside another: the BreadcrumbList
// a WebPage carries as its breadcrumb, the publisher of a WebSite.
func nested(raws []json.RawMessage) []node {
	return collect(raws, true)
}

func collect(raws []json.RawMessage, deep bool) []node {
	var out []node
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, e := range v {
				walk(e)
			}
		case map[string]any:
			if _, ok := v["@type"]; ok {
				out = append(out, node(v))
			}
			for key, child := range v {
				if deep || key == "@graph" {
					walk(child)
				}
			}
		}
	}
	for _, raw := range raws {
		var v any
		if json.Unmarshal(raw, &v) == nil {
			walk(v)
		}
	}
	return out
}

func (c *run) schema() {
	for _, p := range c.site.Pages {
		for _, e := range p.JSONLDErrs {
			c.add("schema.invalid.json", Error, p.Path, "a JSON-LD block does not parse: "+e, "Fix the JSON; Google skips the whole block.")
		}
	}
	for _, p := range c.indexable {
		ns := nodes(p.JSONLD)
		for _, rule := range c.t.Schema {
			if !config.Match(rule.Path, p.Path, c.t.Locales) {
				continue
			}
			for _, want := range rule.Types {
				if !slices.ContainsFunc(nested(p.JSONLD), func(n node) bool { return n.is(want) }) {
					c.add("schema.expected", Warn, p.Path, "the page has no "+want+" structured data", "Add a "+want+" JSON-LD block (schema.org/"+want+").")
				}
			}
		}
		ids := indexByID(ns)
		jobs := 0
		for _, n := range ns {
			switch {
			case n.is("JobPosting"):
				jobs++
				c.jobPosting(p.Path, n, ids)
			case n.is("BreadcrumbList"):
				c.breadcrumb(p.Path, n)
			case n.is("FAQPage"):
				c.faq(p.Path, n, ids)
			case n.is("Product"):
				c.product(p.Path, n, ids)
			case n.is("Article"):
				c.article(p.Path, n, ids)
			case n.is("LocalBusiness"):
				c.fields("schema.localbusiness.fields", Warn, p.Path, n, "name", "address")
				c.fields("schema.localbusiness.fields", Info, p.Path, n, "telephone", "url")
				c.fields("schema.organization.fields", Info, p.Path, n, "logo")
				c.sameAs(p.Path, n)
			case n.is("Organization"):
				c.fields("schema.organization.fields", Info, p.Path, n, "name", "url", "logo")
				c.sameAs(p.Path, n)
			}
		}
		if jobs > 1 {
			c.add("schema.jobposting.listing", Warn, p.Path, "the page carries more than one JobPosting",
				"Put JobPosting only on each job's own page; Google does not allow it on lists of jobs.")
		}
	}
}

func (c *run) sameAs(path string, n node) {
	if !n.has("sameAs") {
		c.add("schema.organization.sameas", Info, path, site.Quote(n.types()[0])+" has no sameAs",
			"List the brand's official profiles (LinkedIn, GitHub, Wikidata, a business directory) in sameAs: search engines tie them into one entity for brand searches.")
	}
}

func (c *run) fields(check string, sev Severity, path string, n node, keys ...string) {
	for _, k := range keys {
		if !n.has(k) {
			c.add(check, sev, path, site.Quote(n.types()[0])+" has no "+k, "Add "+k+" to the "+site.Quote(n.types()[0])+" block.")
		}
	}
}

// jobPosting follows Google's JobPosting rules: the required properties,
// expiry, and the recommended ones that feed the job search filters.
func (c *run) jobPosting(path string, n node, ids idIndex) {
	required := []string{"title", "description", "datePosted", "hiringOrganization"}
	if n.str("jobLocationType") == "TELECOMMUTE" {
		required = append(required, "applicantLocationRequirements")
	} else {
		required = append(required, "jobLocation")
	}
	for _, k := range required {
		if !n.has(k) {
			c.add("schema.jobposting.required", Error, path, "JobPosting has no "+k, "Add "+k+"; without it the job is not shown in Google's job search.")
		}
	}
	if _, ok := n["hiringOrganization"].(map[string]any); ok && !ids.named(n["hiringOrganization"]) {
		c.add("schema.jobposting.required", Error, path, "JobPosting hiringOrganization has no name", "Name the hiring organisation.")
	}
	for _, k := range []string{"baseSalary", "employmentType", "validThrough"} {
		if !n.has(k) {
			c.add("schema.jobposting.recommended", Info, path, "JobPosting has no "+k, "Add "+k+": job search filters on it.")
		}
	}
	if until, ok := parseDeadline(n.str("validThrough")); ok && until.Before(now()) {
		c.add("schema.jobposting.expired", Info, path, "the job's validThrough has passed, so Google treats it as closed",
			"If the role is still open, set validThrough to the real closing date. If it is filled, say so on the page, or remove the page (404/410) or its JobPosting markup.")
	}
}

// parseDeadline reads validThrough. A date alone means the whole day, so it
// reads as the start of the next day. The zone offset may be written
// without its colon, as ISO 8601 allows and many CMSs do: +0200.
func parseDeadline(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05Z0700", "2006-01-02T15:04:05", "2006-01-02T15:04Z07:00",
		"2006-01-02T15:04Z0700", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			if layout == "2006-01-02" {
				t = t.AddDate(0, 0, 1)
			}
			return t, true
		}
	}
	return time.Time{}, false
}

// faq checks that a FAQPage marks up questions with their answers: each
// mainEntity is a Question whose name is the question and whose
// acceptedAnswer carries the answer in text.
func (c *run) faq(path string, n node, ids idIndex) {
	questions := list(n["mainEntity"])
	if len(questions) == 0 {
		c.add("schema.faq.items", Warn, path, "FAQPage has no mainEntity, so it marks up no question", "List each question as a Question in mainEntity.")
		return
	}
	for _, v := range questions {
		q, known := ids.resolve(v)
		if !known {
			continue
		}
		if !q.has("name") {
			c.add("schema.faq.items", Warn, path, "a FAQPage question has no name, which is where the question itself goes", "Write the whole question in the Question's name.")
			return
		}
		answers := list(q["acceptedAnswer"])
		if !slices.ContainsFunc(answers, func(a any) bool { n, known := ids.resolve(a); return !known || n.has("text") }) {
			c.add("schema.faq.items", Warn, path, fmt.Sprintf("the FAQPage question %s has no answer, so there is nothing to show or quote for it", site.Quote(q.str("name"))),
				"Give the Question an acceptedAnswer of type Answer, with the answer in its text.")
			return
		}
	}
}

// product follows Google's product snippet rules: a name, and an offer, a
// review or a rating. An offer needs a price, which may be 0.
func (c *run) product(path string, n node, ids idIndex) {
	const check = "schema.product.fields"
	if !n.has("name") {
		c.add(check, Warn, path, "a Product has no name", "Add name to the Product block.")
		return
	}
	if !n.has("offers") && !n.has("review") && !n.has("aggregateRating") {
		c.add(check, Warn, path, fmt.Sprintf("the Product %s has no offers, review or aggregateRating, and Google shows a product result only with one of them", site.Quote(n.str("name"))),
			"Add offers with the price and its currency, or the reviews and the rating the page shows.")
		return
	}
	for _, v := range list(n["offers"]) {
		o, known := ids.resolve(v)
		if known && !o.has("price") && !o.has("priceSpecification") && !o.has("lowPrice") {
			c.add(check, Warn, path, fmt.Sprintf("an offer of the Product %s names no price, so the result shows none", site.Quote(n.str("name"))),
				"Give the Offer a price and a priceCurrency; an AggregateOffer takes lowPrice.")
			return
		}
	}
}

// list reads a JSON-LD value that may be one object or an array of them.
func list(v any) []any {
	switch v := v.(type) {
	case []any:
		return v
	case map[string]any:
		return []any{v}
	}
	return nil
}

func (c *run) breadcrumb(path string, n node) {
	items := list(n["itemListElement"])
	if len(items) == 0 {
		c.add("schema.breadcrumb.items", Warn, path, "BreadcrumbList has no itemListElement", "List each crumb as a ListItem.")
		return
	}
	for i, it := range items {
		li, _ := it.(map[string]any)
		if position(li["position"]) != i+1 {
			c.add("schema.breadcrumb.position", Warn, path, "BreadcrumbList positions do not count 1, 2, 3", "Number the ListItems from 1 in order.")
			return
		}
		if !node(li).has("name") && !hasNestedName(li["item"]) {
			c.add("schema.breadcrumb.items", Warn, path, "a breadcrumb has no name", "Give every ListItem a name.")
			return
		}
		if i < len(items)-1 && !node(li).has("item") {
			c.add("schema.breadcrumb.items", Warn, path, "a breadcrumb other than the last has no item URL", "Give every ListItem but the last an item URL.")
			return
		}
	}
}

// position reads a ListItem position, which schema.org types as an Integer
// or Text: 1 and "1" are the same place.
func position(v any) int {
	switch v := v.(type) {
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(v))
		return n
	}
	return 0
}

func hasNestedName(v any) bool {
	m, ok := v.(map[string]any)
	return ok && node(m).has("name")
}

// local checks that the structured data names the business the way the
// config does: one name and the same phone numbers everywhere (NAP).
func (c *run) local() {
	b := c.t.Business
	if b == nil {
		return
	}
	phones := map[string]bool{}
	for _, p := range b.Phones {
		phones[digits(p)] = true
	}
	found := false
	for _, p := range c.site.Pages {
		for _, n := range nodes(p.JSONLD) {
			if !n.is("Organization") {
				continue
			}
			found = true
			// A branch may add its place to the name: "Acme — Leeds".
			if name := n.str("name"); name != "" && !sameBusiness(name, b.Name) {
				c.add("local.nap.mismatch", Warn, p.Path, fmt.Sprintf("structured data names the business %s, not %q", site.Quote(name), b.Name), "Use one name everywhere: on the site, Google Business Profile and directories.")
			}
			if tel := n.str("telephone"); tel != "" && len(phones) > 0 && !phones[digits(tel)] {
				c.add("local.nap.mismatch", Warn, p.Path, fmt.Sprintf("structured data lists phone %s, which is not in business.phones", site.Quote(tel)), "Use the same numbers everywhere, or add it to the config.")
			}
		}
	}
	if !found {
		c.add("local.schema.missing", Warn, "", "no page carries Organization or LocalBusiness structured data", "Add an Organization block on the home page and a LocalBusiness block for each office.")
	}
}

func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// sameBusiness accepts the configured name, alone or followed by a branch.
func sameBusiness(name, want string) bool {
	name, want = strings.ToLower(squash(name)), strings.ToLower(squash(want))
	return name == want || strings.HasPrefix(name, want+" ") || strings.HasPrefix(name, want+",")
}

func squash(s string) string { return strings.Join(strings.Fields(s), " ") }
