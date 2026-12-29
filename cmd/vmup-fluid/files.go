//go:build !linux || desktop

package main

import (
	"fmt"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// filesForm is what the user has filled in on a VM's Files tab.
type filesForm struct {
	direction     *fluidui.Property[string] // "up" or "down"
	local, remote *fluidui.Property[string]
	folder        *fluidui.Property[bool]
	compress      *fluidui.Property[bool]
	problem       *fluidui.Property[string]
}

func (s *screen) filesOf(vm string) *filesForm {
	f := s.files[vm]
	if f == nil {
		f = &filesForm{direction: fluidui.NewProperty("up"), local: fluidui.NewProperty(""), remote: fluidui.NewProperty("~/"),
			folder: fluidui.NewProperty(false), compress: fluidui.NewProperty(false), problem: fluidui.NewProperty("")}
		s.files[vm] = f
	}
	return f
}

type filesInputs struct {
	vm      string
	run     bool
	busy    bool
	down    bool
	copies  []desktop.Op
	port    string
	dark    bool
	compact bool
	wide    bool
}

// renderFiles shows the copying of files to and from a VM. How a copy gets on
// is below the form, so that the next can be prepared meanwhile.
func (s *screen) renderFiles() {
	vm := s.vm(s.at.vm)
	if vm == nil {
		return
	}
	f := s.filesOf(vm.Name)
	in := filesInputs{vm: vm.Name, run: vm.State == desktop.VMRunning, busy: s.changing(vm.Name) != nil, down: f.direction.Get() == "down",
		dark: s.palette().dark, compact: s.compact(), wide: s.wide()}
	for _, o := range s.state.Ops {
		if o.VM == vm.Name && o.Copies && len(in.copies) < 5 {
			in.copies = append(in.copies, o)
		}
	}
	for _, p := range vm.Ports {
		if p.Up && p.Remote == "22" {
			in.port = p.Local
		}
	}
	s.region("page", in, func() el {
		if !in.run {
			return empty("files-off", lucide.FolderOpen, vm.Name+" is not running", "Start it to copy files to and from it.")
		}
		return s.filesPage(in, f)
	})
}

func (s *screen) filesPage(in filesInputs, f *filesForm) el {
	direction := fluidui.NewToggleGroup(fluidui.ToggleGroupProps{
		Options: []fluidui.Choice{
			{Value: "up", Text: "Upload", Icons: fluidui.IconSlots{Leading: lucide.Upload}},
			{Value: "down", Text: "Download", Icons: fluidui.IconSlots{Leading: lucide.Download}},
		},
		Values: []string{f.direction.Get()},
		OnChange: func(v []string) {
			if len(v) == 0 || v[0] == f.direction.Get() {
				s.regions["page"] = nil // one of the two is always on
				s.post(s.render)
				return
			}
			f.direction.Set(v[0])
			f.local.Set(map[string]string{"up": "", "down": "~/Downloads"}[v[0]]) // of no use for the other direction
			s.post(s.render)
		},
	}).ID("files-direction")

	pick := func(folder bool) func() {
		return func() {
			go func() {
				if p, err := s.pickPath(folder); err == nil && p != "" {
					f.local.Set(p)
				}
			}()
		}
	}
	chooser := []el{fluidui.Input().ID("files-local").BindValue(f.local).Placeholder("A file or folder").Grow(1).MinWidth(px(0))}
	if !in.down {
		chooser = append(chooser, button("files-pick-file", "File…", 0, fluidui.Outline, pick(false)))
	}
	chooser = append(chooser, button("files-pick-folder", "Folder…", 0, fluidui.Outline, pick(true)))
	labelled := func(id, name, hint string, control el) el {
		return fluidui.FlexColumn(fluidui.NewLabel(name).ID(id+"-label").FontSize(textBody), control.Fluid(), small(id+"-hint", hint).Fluid()).ID(id + "-box").Gap(6).Fluid()
	}
	localName, localHint := "From this computer", "Or drop a file or folder on this page."
	remoteName := "To " + in.vm
	if in.down {
		localName, localHint, remoteName = "To this computer", "A folder, or a new name for the file.", "From "+in.vm
	}
	here := labelled("files-here", localName, localHint, fluidui.FlexRow(chooser...).ID("files-local-row").Gap(space2))
	there := labelled("files-there", remoteName, "~ is your home folder on the VM.", fluidui.Input().ID("files-remote").BindValue(f.remote))
	ends := []el{here, there}
	if in.down {
		ends = []el{there, here}
	}
	options := []el{s.check("files-compress", "Compress on the way, for slow connections", f.compress)}
	if in.down {
		options = append([]el{s.check("files-folder", "It is a folder", f.folder)}, options...)
	}
	verb, glyph := "Upload", lucide.Upload
	if in.down {
		verb, glyph = "Download", lucide.Download
	}
	send := button("files-send", verb, glyph, fluidui.Default, func() {
		cp := desktop.Copy{VM: in.vm, Download: in.down, Local: f.local.Get(), Remote: f.remote.Get(), Recurse: in.down && f.folder.Get(), Compress: f.compress.Get()}
		f.problem.Set("")
		go func() {
			if _, err := s.svc.CopyFiles(cp); err != nil {
				f.problem.Set(sentence(err.Error()))
			}
		}()
	}).Disabled(in.busy)
	form := fluidui.FlexColumn(
		append(append([]el{fluidui.FlexRow(direction).ID("files-direction-row")}, ends...),
			fluidui.FlexColumn(options...).ID("files-options").Gap(space2),
			s.problemText("files-problem", f.problem),
			fluidui.FlexRow(small("files-overwrite", "Files of the same name are overwritten.").Grow(1), send).ID("files-actions").Gap(space3).Align(fluidui.AlignCenter).Fluid(),
		)...,
	).ID("files-form").Gap(space4).NoShrink().Padding(space4).Fluid().
		Background(fluidui.Paint{Theme: fluidui.ColorCard}).Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard)
	if !in.down {
		form = form.OnFileDrop(func(paths []string) error {
			if len(paths) > 0 {
				f.local.Set(paths[0])
			}
			return nil
		})
	}
	var parts []el
	if len(in.copies) > 0 {
		var rows []el
		for _, o := range in.copies {
			rows = append(rows, s.copyRow(o))
		}
		parts = append(parts, section("copies", "Recent copies", el{}, rows...))
	}
	return scrollRegion("page", s.formColumns(), s.twoColumns("files-columns", []el{form}, append(parts, s.ownTools(in)))...)
}

func (s *screen) check(id, name string, on *fluidui.Property[bool]) el {
	return fluidui.FlexRow(
		fluidui.Checkbox().ID(id).AccessibleName(name).BindChecked(on),
		fluidui.NewLabel(name).ID(id+"-label").For(id).FontSize(textBody),
	).ID(id + "-row").Align(fluidui.AlignCenter).Gap(space2)
}

func (s *screen) copyRow(o desktop.Op) el {
	id := fmt.Sprint("copy-", o.ID)
	glyph, ink := opGlyph(s.palette(), o)
	detail := clock(o.Started)
	parts := []el{text(id+"-title", o.Title).Weight(500).Truncate()}
	if o.Progress != nil {
		detail = fmt.Sprintf("%d%% · %s", o.Progress.Percent, o.Progress.Detail)
		parts = append(parts, fluidui.NewProgress(float64(o.Progress.Percent)/100).ID(id+"-bar").Fluid().Height(px(4)))
	} else if o.Message != "" {
		detail = sentence(o.Message)
	} else if o.Ended != 0 {
		detail += ", took " + took(o)
	}
	parts = append(parts, small(id+"-detail", detail).Truncate())
	end := s.link(id+"-log", "Show log", func() { s.op[o.VM] = o.ID; s.go_(place{pageMachine, o.VM, tabActivity}) })
	if o.Status == desktop.OpRunning {
		end = s.link(id+"-cancel", "Cancel", func() { s.svc.Cancel(o.ID) }).Disabled(o.Cancelling)
	}
	return row(id, icon(id+"-icon", glyph, 16, ink),
		fluidui.FlexColumn(parts...).ID(id+"-text").Gap(3).Grow(1).Basis(px(0)).MinWidth(px(0)), end)
}

// ownTools offers a tunnel for scp, rsync and the like.
func (s *screen) ownTools(in filesInputs) el {
	if in.port == "" {
		open := button("transfer-open", "Open tunnel", lucide.Plug, fluidui.Outline, func() {
			s.start("Could not open the tunnel", func() (int, error) { return s.svc.OpenTransferTunnel(in.vm) })
		}).Disabled(in.busy)
		return section("transfer", "Use your own tools", el{}, row("transfer-off",
			text("transfer-text", "A tunnel to the VM's SSH port lets scp, rsync and sftp on this computer reach it.").Muted().Grow(1).Basis(px(0)), open))
	}
	var rows []el
	for i, c := range s.svc.TransferCommands(in.vm) {
		id := fmt.Sprint("transfer-", i)
		rows = append(rows, row(id, mono(id+"-text", c).Truncate().Grow(1).Basis(px(0)).MinWidth(px(0)), s.copyButton(id+"-copy", "Copy the command", c)))
	}
	if len(rows) == 0 {
		rows = append(rows, row("transfer-none", text("transfer-none-text", "The tunnel is on port "+in.port+".")))
	}
	return section("transfer", "Use your own tools", s.link("transfer-close", "Close tunnel", func() {
		s.do("Could not close the tunnel", func() error { s.svc.CloseTransferTunnel(in.vm); return nil })
	}), rows...)
}
