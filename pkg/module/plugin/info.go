package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
)

// ReadInfo runs the module program (or launcher file) at path with --info
// and returns its Description. Use a ctx with a deadline; the program is
// killed when it expires.
func ReadInfo(ctx context.Context, path string) (Description, error) {
	cmd, err := command(ctx, path, "--"+InfoFlag)
	if err != nil {
		return Description{}, fmt.Errorf("read module info: %w", err)
	}
	prepare(cmd)
	out, err := cmd.Output()
	if err != nil {
		if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && len(exit.Stderr) > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		return Description{}, fmt.Errorf("read module info: %w", err)
	}
	var d Description
	if err := json.Unmarshal(out, &d); err != nil {
		return Description{}, fmt.Errorf("decode module info: %w", err)
	}
	if err := d.validate(); err != nil {
		return Description{}, fmt.Errorf("module info: %w", err)
	}
	return d, nil
}

// RunInstall runs the driver program (or launcher file) at path with
// --install, which adds the module at src to the driver. Use a ctx with a
// deadline; the program is killed when it expires.
func RunInstall(ctx context.Context, path, src string) error {
	return runChange(ctx, path, InstallFlag, src)
}

// RunRemove runs the driver program (or launcher file) at path with
// --remove, which takes the module id out of the driver. Use a ctx with a
// deadline; the program is killed when it expires.
func RunRemove(ctx context.Context, path, id string) error {
	return runChange(ctx, path, RemoveFlag, id)
}

// runChange runs a driver program with --flag=value and waits for it. What
// the program wrote to stderr explains a failure.
func runChange(ctx context.Context, path, flag, value string) error {
	cmd, err := command(ctx, path, "--"+flag+"="+value)
	if err != nil {
		return err
	}
	prepare(cmd)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// moduleSuffix is a file name suffix a driver may name: a dot and what
// follows it, such as ".zip" or ".module.json".
var moduleSuffix = regexp.MustCompile(`^(\.[A-Za-z0-9_-]+)+$`)

// validate checks the structure of a description read from a program.
func (d Description) validate() error {
	self := d.Identity()
	if self.ID == "" {
		return errors.New("no ID")
	}
	if err := adapter.ValidateSettings(self.Metadata.Settings); err != nil {
		return fmt.Errorf("%s: %w", self.ID, err)
	}
	if !d.IsDriver() {
		return nil
	}
	if len(d.Driver.Modules) == 0 && !d.Driver.InstallAble {
		return fmt.Errorf("driver %s contains no modules", self.ID)
	}
	for _, suffix := range d.Driver.ModuleSuffix {
		if !moduleSuffix.MatchString(suffix) {
			return fmt.Errorf("driver %s: invalid module suffix %q", self.ID, suffix)
		}
	}
	seen := make(map[string]bool, len(d.Driver.Modules))
	for _, m := range d.Driver.Modules {
		if m.Kind != "" {
			return fmt.Errorf("driver %s: module %s must be a plain module", self.ID, m.ID)
		}
		if m.ID == "" {
			return fmt.Errorf("driver %s: a module has no ID", self.ID)
		}
		if m.ID == self.ID || seen[m.ID] {
			return fmt.Errorf("driver %s: duplicate ID %s", self.ID, m.ID)
		}
		seen[m.ID] = true
		if err := adapter.ValidateSettings(m.Metadata.Settings); err != nil {
			return fmt.Errorf("driver %s: module %s: %w", self.ID, m.ID, err)
		}
	}
	return nil
}
