package web

import (
	"fmt"
	"math"
	"strings"
	"time"

	"pmo-si/internal/project"
)

// Gráfico de andamento (funcionalidade 2.1): SVG montado no servidor, sem biblioteca nem JavaScript.

const (
	chartW, chartH           = 720.0, 260.0
	chartL, chartR           = 44.0, 12.0
	chartTop, chartBottom    = 12.0, 28.0
	chartGridLines           = 4
	chartMaxDots             = 60 // acima disso, só a linha: os pontos virariam um borrão
	burnup, burndown, noPlan = "burnup", "burndown", "none"
)

// chartLine é uma linha do gráfico. Key é o final da chave do dicionário (chart.*) e a classe CSS.
type chartLine struct {
	Key  string
	Path string
	Dots []chartDot
	Last int
}

type chartDot struct {
	X, Y  string
	Day   time.Time
	Value int
}

type chartGrid struct {
	Y     string
	Label int
}

type chartData struct {
	Kind        string
	Width       float64
	Height      float64
	Left, Right float64
	AxisY       float64
	Lines       []chartLine
	Grid        []chartGrid
	First, End  time.Time
	Rows        []project.Snapshot // tabela com os mesmos números
}

func fnum(v float64) string { return fmt.Sprintf("%.1f", v) }

// niceStep arredonda o passo da escala para 1, 2 ou 5 vezes potência de 10.
func niceStep(maxV int) int {
	raw := float64(maxV) / chartGridLines
	if raw <= 1 {
		return 1
	}
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, m := range []float64{1, 2, 5, 10} {
		if m*mag >= raw {
			return int(m * mag)
		}
	}
	return int(10 * mag)
}

// buildChart monta o burn-up (o que foi feito, subindo) ou o burn-down (o que falta, descendo).
func buildChart(snaps []project.Snapshot, kind string) chartData {
	c := chartData{Kind: kind, Width: chartW, Height: chartH, Left: chartL, Right: chartW - chartR, AxisY: chartH - chartBottom}
	maxV := 0
	for _, s := range snaps {
		maxV = max(maxV, s.Total)
	}
	if len(snaps) == 0 || maxV == 0 {
		c.Kind = noPlan
		return c
	}
	c.First, c.End = snaps[0].Day, snaps[len(snaps)-1].Day
	for i := len(snaps) - 1; i >= 0; i-- {
		c.Rows = append(c.Rows, snaps[i])
	}
	step := niceStep(maxV)
	top := (maxV + step - 1) / step * step
	y := func(v int) string { return fnum(c.AxisY - float64(v)/float64(top)*(c.AxisY-chartTop)) }
	for v := 0; v <= top; v += step {
		c.Grid = append(c.Grid, chartGrid{y(v), v})
	}
	span := c.End.Sub(c.First).Hours()
	x := func(d time.Time) string {
		if span == 0 {
			return fnum((c.Left + c.Right) / 2)
		}
		return fnum(c.Left + d.Sub(c.First).Hours()/span*(c.Right-c.Left))
	}
	add := func(key string, value func(project.Snapshot) int) {
		l := chartLine{Key: key}
		var path strings.Builder
		for i, s := range snaps {
			v := value(s)
			cmd := "L"
			if i == 0 {
				cmd = "M"
			}
			path.WriteString(cmd + x(s.Day) + " " + y(v))
			if len(snaps) <= chartMaxDots && key != "total" {
				l.Dots = append(l.Dots, chartDot{x(s.Day), y(v), s.Day, v})
			}
			l.Last = v
		}
		l.Path = path.String()
		c.Lines = append(c.Lines, l)
	}
	if kind == burndown {
		add("left_planned", func(s project.Snapshot) int { return s.Total - s.Planned })
		add("left", func(s project.Snapshot) int { return s.Total - s.Done })
		return c
	}
	add("total", func(s project.Snapshot) int { return s.Total })
	add("planned", func(s project.Snapshot) int { return s.Planned })
	add("done", func(s project.Snapshot) int { return s.Done })
	return c
}
