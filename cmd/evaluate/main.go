// evaluate проверяет качество аналитики на синтетических данных
// с известной разметкой аномалий и печатает таблицу результатов.
//
//	go run ./cmd/evaluate -n 20000 -seed 42
package main

import (
	"flag"
	"fmt"
	"math/rand"
	"os"
	"text/tabwriter"

	"simple-service/internal/analytics"
)

func main() {
	n := flag.Int("n", 20000, "points per scenario")
	seed := flag.Int64("seed", 42, "random seed")
	window := flag.Int("window", 50, "rolling window size")
	threshold := flag.Float64("threshold", 2, "z-score threshold")
	flag.Parse()

	cfg := analytics.Config{WindowSize: *window, Threshold: *threshold, MinSamples: 10}
	fmt.Printf("window=%d threshold=%.1f points=%d seed=%d\n\n", cfg.WindowSize, cfg.Threshold, *n, *seed)

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "scenario\tforecast acc\tdetect acc\tprecision\trecall\tFPR\tTP\tFP\tFN\t")
	for _, s := range analytics.Scenarios() {
		rep := analytics.Score(cfg, s.Generate(*n, rand.New(rand.NewSource(*seed))))
		fmt.Fprintf(tw, "%s\t%.1f%%\t%.1f%%\t%.1f%%\t%.1f%%\t%.1f%%\t%d\t%d\t%d\t\n",
			s.Name, rep.ForecastAcc*100, rep.Accuracy()*100, rep.Precision()*100,
			rep.Recall()*100, rep.FPR()*100, rep.TP, rep.FP, rep.FN)
	}
	tw.Flush()
}
