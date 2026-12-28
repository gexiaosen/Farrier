// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
)

func padCells(s string, width int) string {
	used := 0
	for _, r := range s {
		used += runeCellWidth(r)
	}
	for used < width {
		s += " "
		used++
	}
	return s
}

func wingetRow(name, id, ver, avail, src string) string {
	return padCells(name, 34) + padCells(id, 35) + padCells(ver, 14) + padCells(avail, 14) + src
}

func wingetTable(header [5]string, rows ...[5]string) string {
	out := wingetRow(header[0], header[1], header[2], header[3], header[4]) + "\n"
	dashes := 34 + 35 + 14 + 14 + 8
	for i := 0; i < dashes; i++ {
		out += "-"
	}
	out += "\n"
	for _, r := range rows {
		out += wingetRow(r[0], r[1], r[2], r[3], r[4]) + "\n"
	}
	return out
}

var wingetSampleEnglish = wingetTable([5]string{"Name", "Id", "Version", "Available", "Source"},
	[5]string{"Microsoft Visual C++ 2015-2022", "Microsoft.VCRedist.2015+.x64", "14.36.32532.0", "14.40.33810.0", "winget"},
	[5]string{"Visual Studio Code", "Microsoft.VisualStudioCode", "1.90.0", "1.95.0", "winget"},
	[5]string{"Git", "Git.Git", "2.45.0", "2.47.0", "winget"},
) + "\n2 upgrades available.\n"

func TestParseWingetUpgradeTableEnglish(t *testing.T) {
	pkgs := ParseWingetUpgradeTable(wingetSampleEnglish)
	if len(pkgs) != 3 {
		t.Fatalf("got %d packages: %+v", len(pkgs), pkgs)
	}
	want := WingetPackage{
		Name:             "Visual Studio Code",
		ID:               "Microsoft.VisualStudioCode",
		InstalledVersion: "1.90.0",
		AvailableVersion: "1.95.0",
		Source:           "winget",
	}
	if pkgs[1] != want {
		t.Fatalf("row 1 = %+v, want %+v", pkgs[1], want)
	}
}

func TestParseWingetUpgradeTableLocalizedAndSpaces(t *testing.T) {
	out := "\x1b[?25l" + wingetTable([5]string{"名称", "标识符", "版本", "可用", "源"},
		[5]string{"腾讯 QQ", "Tencent.QQ", "9.7.17", "9.9.15", "winget"},
		[5]string{"7-Zip (x64)", "7zip.7zip", "23.01", "24.09", "winget"},
	) + "\n有 2 个可用的升级。\r\n"
	pkgs := ParseWingetUpgradeTable(out)
	if len(pkgs) != 2 {
		t.Fatalf("got %d packages: %+v", len(pkgs), pkgs)
	}
	if pkgs[0].ID != "Tencent.QQ" || pkgs[1].AvailableVersion != "24.09" {
		t.Fatalf("unexpected rows: %+v", pkgs)
	}
}

func TestParseWingetUpgradeTableNoUpdates(t *testing.T) {
	if pkgs := ParseWingetUpgradeTable("No applicable update found.\n"); len(pkgs) != 0 {
		t.Fatalf("got %+v", pkgs)
	}
	if pkgs := ParseWingetUpgradeTable(""); len(pkgs) != 0 {
		t.Fatalf("got %+v", pkgs)
	}
}

func TestMatchWinget(t *testing.T) {
	pkgs := ParseWingetUpgradeTable(wingetSampleEnglish)
	app := model.InstalledApp{Name: "Microsoft Visual C++ 2015-2022 Redistributable (x64)", ShortVersion: "14.36.32532.0"}
	p, ok := MatchWinget(app, pkgs)
	if !ok || p.ID != "Microsoft.VCRedist.2015+.x64" {
		t.Fatalf("match = %+v, %v", p, ok)
	}
	app2 := model.InstalledApp{Name: "Visual Studio Code", ShortVersion: "1.90.0"}
	if p, ok := MatchWinget(app2, pkgs); !ok || p.ID != "Microsoft.VisualStudioCode" {
		t.Fatalf("match2 = %+v, %v", p, ok)
	}
	if _, ok := MatchWinget(model.InstalledApp{Name: "Completely Different App"}, pkgs); ok {
		t.Fatal("unexpected match")
	}
}

func TestMatchWingetTruncatedName(t *testing.T) {
	pkgs := []WingetPackage{{Name: "Microsoft Visual C++ 201…", ID: "Microsoft.VCRedist.2015+.x64", InstalledVersion: "14.36", AvailableVersion: "14.40", Source: "winget"}}
	app := model.InstalledApp{Name: "Microsoft Visual C++ 2015-2022 Redistributable (x64)"}
	if p, ok := MatchWinget(app, pkgs); !ok || p.ID != "Microsoft.VCRedist.2015+.x64" {
		t.Fatalf("match = %+v, %v", p, ok)
	}
}
