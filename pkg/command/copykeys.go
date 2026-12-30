package command

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

// maxKeyFile is what one file may hold: the limit Kubernetes sets for a whole Secret.
const maxKeyFile = 1 << 20

// newCopyKeysCommand is the init container of an image with no shell (ADR-0241 §7): a mounted Secret is
// readable by a group, and our services refuse such a key. It starts nothing of the service.
func newCopyKeysCommand() *cobra.Command {
	var from, to string
	cmd := &cobra.Command{
		Use:           "copy-keys",
		Short:         "Copie les clés d'un dossier vers un autre, lisibles par leur seul propriétaire (0400)",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: false,
		RunE: func(cmd *cobra.Command, _ []string) error {
			names, err := copyKeys(from, to)
			if err != nil {
				return fmt.Errorf("copy-keys: %w", err)
			}
			// The names, never the contents.
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "copy-keys: %s, readable by their owner only, in %s\n", strings.Join(names, ", "), to)
			return err
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "Dossier lu : un Secret Kubernetes monté")
	cmd.Flags().StringVar(&to, "to", "", "Dossier écrit, qui existe : un volume en mémoire")
	_ = cmd.MarkFlagRequired("from")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

// copyKeys copies every file directly in from to to, mode 0400, and gives their names. A file is there
// whole or not at all, and one already there is replaced: an init container may run twice.
func copyKeys(from, to string) ([]string, error) {
	entries, err := os.ReadDir(from)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		// "..data" and the like are how Kubernetes swaps a Secret; the keys are links through them.
		if strings.HasPrefix(entry.Name(), "..") {
			continue
		}
		if err := copyKey(filepath.Join(from, entry.Name()), filepath.Join(to, entry.Name())); err != nil {
			return nil, err
		}
		names = append(names, entry.Name())
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s holds no file", from)
	}
	return names, nil
}

func copyKey(from, to string) (err error) {
	info, err := os.Stat(from)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", from)
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	content, err := io.ReadAll(io.LimitReader(in, maxKeyFile+1))
	if err != nil {
		return err
	}
	if len(content) == 0 || len(content) > maxKeyFile {
		return fmt.Errorf("%s must hold 1 to %d bytes", from, maxKeyFile)
	}
	out, err := os.CreateTemp(filepath.Dir(to), "..copy-*") // 0600 from the start
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(out.Name()))
		}
	}()
	_, err = out.Write(content)
	if err = errors.Join(err, out.Chmod(0o400), out.Close()); err != nil {
		return err
	}
	return os.Rename(out.Name(), to)
}
