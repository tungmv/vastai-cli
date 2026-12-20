package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

// offer is a subset of the POST /api/v0/bundles response, limited to what an
// agent needs to decide where to rent.
type offer struct {
	ID          int64   `json:"id"`
	MachineID   int64   `json:"machine_id"`
	GPUName     string  `json:"gpu_name"`
	NumGPUs     int     `json:"num_gpus"`
	GPUVRAMMB   float64 `json:"gpu_total_ram"`
	DPHTotal    float64 `json:"dph_total"`
	DPHBase     float64 `json:"dph_base"`
	StorageCost float64 `json:"storage_cost"`
	Reliability float64 `json:"reliability2"`
	Verified    bool    `json:"verified"`
	Rentable    bool    `json:"rentable"`
	Geolocation string  `json:"geolocation"`
	StaticIP    bool    `json:"static_ip"`
	InetDown    float64 `json:"inet_down"`
	InetUp      float64 `json:"inet_up"`
	DiskSpace   float64 `json:"disk_space"`
	CPUCores    int     `json:"cpu_cores"`
	CPURAMMB    float64 `json:"cpu_ram"`
	ComputeCap  float64 `json:"compute_cap"`
	CUDA        float64 `json:"cuda_max_good"`
	DLPerfPerD  float64 `json:"dlperf_per_dphtotal"`
	MinBid      float64 `json:"min_bid"`
	IsBid       bool    `json:"is_bid"`
	Duration    float64 `json:"duration"`
	MachineDirS int     `json:"direct_port_count"`
}

// normalizeGPU maps the underscore form used in the docs and the official CLI
// (RTX_4090, A100_SXM4) to the space form the API actually filters on. Filtering
// with the underscore form silently returns zero offers.
func normalizeGPU(name string) string {
	if strings.Contains(name, " ") || !strings.Contains(name, "_") {
		return name
	}
	return strings.ReplaceAll(name, "_", " ")
}

func normalizeGPUs(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = normalizeGPU(n)
	}
	return out
}

var offerList = []string{"id", "gpu_name", "num_gpus", "dph_total", "reliability2", "geolocation",
	"verified", "rentable", "machine_id", "gpu_total_ram", "disk_space", "cpu_cores", "cpu_ram",
	"inet_down", "inet_up", "compute_cap", "cuda_max_good", "dlperf_per_dphtotal", "min_bid",
	"static_ip", "duration", "storage_cost", "direct_port_count", "is_bid", "dph_base"}

func cmdOffers(g *globals, args []string) error {
	if len(args) == 0 {
		return usageErr("usage: vastai-cli offers search|show|gpus")
	}
	sub := args[0]
	fs := flag.NewFlagSet("offers "+sub, flag.ContinueOnError)
	g.register(fs)
	gpu := fs.String("gpu", "", "GPU model (repeatable via comma), e.g. RTX_4090,A100_PCIE")
	numGPUs := fs.Int("num-gpus", 1, "minimum number of GPUs")
	minRAM := fs.Float64("gpu-ram", 0, "minimum GPU RAM in GB")
	maxPrice := fs.Float64("max-price", 0, "maximum total $/hr")
	minReliability := fs.Float64("reliability", 0, "minimum reliability 0-1 (e.g. 0.99)")
	country := fs.String("country", "", "comma list of 2-letter country codes")
	minDisk := fs.Float64("disk", 0, "minimum free disk in GB")
	minDLPerf := fs.Float64("dlperf", 0, "minimum DLPerf per $/hr")
	typ := fs.String("type", "ondemand", "ondemand|bid|reserved")
	order := fs.String("order", "dph_total", "sort field")
	dir := fs.String("dir", "asc", "asc|desc")
	limit := fs.Int("limit", 10, "max offers")
	verified := fs.Bool("verified", true, "only verified machines")
	rentable := fs.Bool("rentable", true, "only rentable machines")
	gpuArch := fs.String("gpu-arch", "", "nvidia|amd")
	minCUDA := fs.Float64("min-cuda", 0, "minimum CUDA version")
	datacenter := fs.Bool("datacenter", false, "only datacenter offers")
	if err := parseAll(fs, args[1:]); err != nil {
		return err
	}
	a, err := newApp(g)
	if err != nil {
		return err
	}

	switch sub {
	case "search":
		body := map[string]any{
			"type":     *typ,
			"limit":    *limit,
			"verified": map[string]any{"eq": *verified},
			"rentable": map[string]any{"eq": *rentable},
			"rented":   map[string]any{"eq": false},
			"order":    [][]string{{*order, *dir}},
		}
		if *gpu != "" {
			names := normalizeGPUs(splitList(*gpu))
			if len(names) == 1 {
				body["gpu_name"] = map[string]any{"eq": names[0]}
			} else {
				body["gpu_name"] = map[string]any{"in": names}
			}
		}
		if *numGPUs > 0 {
			body["num_gpus"] = map[string]any{"gte": *numGPUs}
		}
		if *minRAM > 0 {
			body["gpu_ram"] = map[string]any{"gte": *minRAM * 1024} // API is MB
		}
		if *maxPrice > 0 {
			body["dph_total"] = map[string]any{"lte": *maxPrice}
		}
		if *minReliability > 0 {
			body["reliability"] = map[string]any{"gte": *minReliability}
		}
		if *country != "" {
			body["geolocation"] = map[string]any{"in": splitList(*country)}
		}
		if *minDisk > 0 {
			body["disk_space"] = map[string]any{"gte": *minDisk}
		}
		if *minDLPerf > 0 {
			body["dlperf_per_dphtotal"] = map[string]any{"gte": *minDLPerf}
		}
		if *gpuArch != "" {
			body["gpu_arch"] = map[string]any{"eq": *gpuArch}
		}
		if *minCUDA > 0 {
			body["cuda_max_good"] = map[string]any{"gte": *minCUDA}
		}
		if *datacenter {
			body["datacenter"] = map[string]any{"eq": true}
		}
		var out struct {
			Offers []offer `json:"offers"`
		}
		raw, err := a.getJSON("POST", "/api/v0/bundles", body, &out)
		if err != nil {
			return err
		}
		if len(out.Offers) == 0 {
			fmt.Fprintf(os.Stderr, "no offers matched. GPU names are space-separated and case-sensitive (e.g. RTX 4090); use 'offers gpus' to list them.\n")
		}
		rows := make([][]string, 0, len(out.Offers))
		for _, o := range out.Offers {
			rows = append(rows, []string{
				itoa(o.ID), o.GPUName, strconv.Itoa(o.NumGPUs),
				fnum(o.DPHTotal, 3), fnum(o.Reliability, 3), o.Geolocation,
				strconv.FormatBool(o.Verified), itoa(o.MachineID),
			})
		}
		return a.emit(raw, []string{"ID", "GPU", "N", "$/HR", "RELIAB", "LOCATION", "VERIFIED", "MACHINE"}, rows, out.Offers)

	case "show":
		if fs.NArg() != 1 {
			return usageErr("usage: vastai-cli offers show <offer_id> [--gpu MODEL]")
		}
		want, err := strconv.ParseInt(fs.Arg(0), 10, 64)
		if err != nil {
			return usageErr("offer id must be numeric")
		}
		// The bundles endpoint has no offer-by-id filter (an id filter returns
		// an empty list), so scan a page and, since the id space is not ordered
		// by price, a second page ordered the other way.
		var scanned int
		for _, order := range [][]string{{"dph_total", "asc"}, {"dph_total", "desc"}} {
			body := map[string]any{
				"limit":    2000,
				"rentable": map[string]any{"eq": true},
				"order":    [][]string{order},
			}
			if *gpu != "" {
				body["gpu_name"] = map[string]any{"eq": normalizeGPU(*gpu)}
			}
			var out struct {
				Offers []offer `json:"offers"`
			}
			raw, err := a.getJSON("POST", "/api/v0/bundles", body, &out)
			if err != nil {
				return err
			}
			scanned += len(out.Offers)
			for _, o := range out.Offers {
				if o.ID == want {
					return a.emit(raw, nil, nil, o)
				}
			}
		}
		return fmt.Errorf("offer %d is no longer listed (%d rentable offers scanned); re-run 'offers search'", want, scanned)

	case "gpus":
		body := map[string]any{"limit": 2000, "rentable": map[string]any{"eq": true},
			"order": [][]string{{"dph_total", "asc"}}, "type": *typ}
		if *verified {
			body["verified"] = map[string]any{"eq": true}
		}
		var out struct {
			Offers []offer `json:"offers"`
		}
		raw, err := a.getJSON("POST", "/api/v0/bundles", body, &out)
		if err != nil {
			return err
		}
		type agg struct {
			GPU     string  `json:"gpu_name"`
			Offers  int     `json:"offers"`
			MinDPH  float64 `json:"min_dph_total"`
			MaxGPUs int     `json:"max_num_gpus"`
			VRAMGB  float64 `json:"gpu_ram_gb"`
		}
		m := map[string]*agg{}
		for _, o := range out.Offers {
			x := m[o.GPUName]
			if x == nil {
				x = &agg{GPU: o.GPUName, MinDPH: o.DPHTotal, VRAMGB: o.GPUVRAMMB / 1024}
				m[o.GPUName] = x
			}
			x.Offers++
			if o.DPHTotal < x.MinDPH {
				x.MinDPH = o.DPHTotal
			}
			if o.NumGPUs > x.MaxGPUs {
				x.MaxGPUs = o.NumGPUs
			}
		}
		list := make([]agg, 0, len(m))
		for _, v := range m {
			list = append(list, *v)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].MinDPH < list[j].MinDPH })
		rows := make([][]string, 0, len(list))
		for _, x := range list {
			rows = append(rows, []string{x.GPU, strconv.Itoa(x.Offers), fnum(x.MinDPH, 3),
				strconv.Itoa(x.MaxGPUs), fnum(x.VRAMGB, 0)})
		}
		return a.emit(raw, []string{"GPU", "OFFERS", "MIN_$/HR", "MAX_N", "VRAM_GB"}, rows, list)

	default:
		return usageErr("usage: vastai-cli offers search|show|gpus")
	}
}

func splitList(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
