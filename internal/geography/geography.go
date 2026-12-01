// Package geography resolves approximate country and locality labels offline.
package geography

import (
	"bufio"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
)

// Natural Earth 1:10m Admin 0 Countries v5.1.2 (public domain):
// https://www.naturalearthdata.com/about/terms-of-use/
// Reduced to names, codes and polygons rounded to five decimal places.
//
//go:embed countries.json.gz
var countriesData string

// Contains modified GeoNames data from https://www.geonames.org/ (CC BY 4.0,
// https://creativecommons.org/licenses/by/4.0/). cities500 dump dated 2026-11-30,
// reduced to coordinates, country code and name; excludes historical, abandoned,
// destroyed and other non-current settlement classes.
//
//go:embed cities.tsv.gz
var citiesData string

const (
	cityRadiusKm  = 10
	earthRadiusKm = 6371.0088
)

var (
	cityCellSize = 2 * math.Sin(cityRadiusKm/(2*earthRadiusKm))
	loadIndex    = sync.OnceValues(readIndex)
)

type point [2]float64 // longitude, latitude
type vector [3]float64
type tile [2]int
type cell [3]int

type country struct {
	Code     string      `json:"code"`
	Name     string      `json:"name"`
	Polygons [][][]point `json:"polygons"`
}

type polygon struct {
	code, name string
	rings      [][]point
	min, max   point
}

type city struct {
	code, name string
	position   vector
}

type index struct {
	countries map[tile][]*polygon
	cities    map[cell][]city
}

// Lookup returns an approximate country from mapped land boundaries and the
// closest catalogued locality in that country within 10 km. Empty labels mean
// no match. A locality point is not evidence of municipal containment.
func Lookup(lat, lon float64) (country, city string, err error) {
	idx, err := loadIndex()
	if err != nil {
		return "", "", err
	}
	p := point{lon, lat}
	for _, poly := range idx.countries[countryTile(p)] {
		if poly.contains(p) {
			return poly.name, idx.nearestCity(poly.code, unitVector(lat, lon)), nil
		}
	}
	return "", "", nil
}

func readIndex() (*index, error) {
	r, err := gzip.NewReader(strings.NewReader(countriesData))
	if err != nil {
		return nil, fmt.Errorf("open embedded country data: %w", err)
	}
	defer r.Close()
	var countries []country
	if err := json.NewDecoder(r).Decode(&countries); err != nil {
		return nil, fmt.Errorf("decode embedded country data: %w", err)
	}
	idx := &index{countries: make(map[tile][]*polygon), cities: make(map[cell][]city)}
	for _, c := range countries {
		for _, rings := range c.Polygons {
			if len(rings) == 0 || len(rings[0]) < 4 {
				continue
			}
			p := &polygon{code: c.Code, name: c.Name, rings: rings, min: rings[0][0], max: rings[0][0]}
			for _, vertex := range rings[0] {
				for axis := range vertex {
					p.min[axis] = min(p.min[axis], vertex[axis])
					p.max[axis] = max(p.max[axis], vertex[axis])
				}
			}
			first, last := countryTile(p.min), countryTile(p.max)
			for x := first[0]; x <= last[0]; x++ {
				for y := first[1]; y <= last[1]; y++ {
					t := tile{x, y}
					idx.countries[t] = append(idx.countries[t], p)
				}
			}
		}
	}
	if err := idx.readCities(); err != nil {
		return nil, err
	}
	return idx, nil
}

func (idx *index) readCities() error {
	r, err := gzip.NewReader(strings.NewReader(citiesData))
	if err != nil {
		return fmt.Errorf("open embedded city data: %w", err)
	}
	defer r.Close()
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.SplitN(scanner.Text(), "\t", 4)
		if len(fields) != 4 {
			return fmt.Errorf("invalid embedded city record")
		}
		lat, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			return fmt.Errorf("parse embedded city latitude: %w", err)
		}
		lon, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			return fmt.Errorf("parse embedded city longitude: %w", err)
		}
		position := unitVector(lat, lon)
		key := cityCell(position)
		idx.cities[key] = append(idx.cities[key], city{code: fields[2], name: fields[3], position: position})
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read embedded city data: %w", err)
	}
	return nil
}

func countryTile(p point) tile {
	return tile{int(math.Floor(p[0] / 2)), int(math.Floor(p[1] / 2))}
}

func (p polygon) contains(q point) bool {
	if q[0] < p.min[0] || q[0] > p.max[0] || q[1] < p.min[1] || q[1] > p.max[1] {
		return false
	}
	if !ringContains(p.rings[0], q) {
		return false
	}
	for _, hole := range p.rings[1:] {
		if ringContains(hole, q) {
			return false
		}
	}
	return true
}

func ringContains(ring []point, p point) bool {
	var inside bool
	prev := ring[len(ring)-1]
	for _, next := range ring {
		if (prev[1] > p[1]) != (next[1] > p[1]) {
			crossing := (next[0]-prev[0])*(p[1]-prev[1])/(next[1]-prev[1]) + prev[0]
			if p[0] < crossing {
				inside = !inside
			}
		}
		prev = next
	}
	return inside
}

func unitVector(lat, lon float64) vector {
	latSin, latCos := math.Sincos(lat * math.Pi / 180)
	lonSin, lonCos := math.Sincos(lon * math.Pi / 180)
	return vector{latCos * lonCos, latCos * lonSin, latSin}
}

func cityCell(v vector) cell {
	return cell{
		int(math.Floor(v[0] / cityCellSize)),
		int(math.Floor(v[1] / cityCellSize)),
		int(math.Floor(v[2] / cityCellSize)),
	}
}

func (idx *index) nearestCity(code string, p vector) string {
	origin := cityCell(p)
	best := cityCellSize * cityCellSize
	var name string
	for x := origin[0] - 1; x <= origin[0]+1; x++ {
		for y := origin[1] - 1; y <= origin[1]+1; y++ {
			for z := origin[2] - 1; z <= origin[2]+1; z++ {
				for _, c := range idx.cities[cell{x, y, z}] {
					if c.code != code {
						continue
					}
					dx, dy, dz := p[0]-c.position[0], p[1]-c.position[1], p[2]-c.position[2]
					dist := dx*dx + dy*dy + dz*dz
					if dist < best || (dist == best && (name == "" || c.name < name)) {
						best, name = dist, c.name
					}
				}
			}
		}
	}
	return name
}
