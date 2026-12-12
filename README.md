# fiso

Edit ISO files like any other archive. A single binary for Windows, macOS, Linux and FreeBSD, with nothing to install.

```sh
fiso edit my.iso /boot/grub/grub.cfg   # edit one file in your editor, saved back into the ISO
```

Bootable ISOs stay bootable (BIOS and UEFI, from CD/DVD and USB).

## Install

**Windows** (PowerShell):

```powershell
irm https://raw.githubusercontent.com/lhladky/fiso/main/install.ps1 | iex
```

**macOS / Linux / FreeBSD**:

```sh
curl -fsSL https://raw.githubusercontent.com/lhladky/fiso/main/install.sh | sh
```

Open a new terminal afterwards and run `fiso`. Run the same line again to update.

Or download a binary from [Releases](https://github.com/lhladky/fiso/releases) yourself.

## Usage

```sh
fiso ls my.iso [path]                  # list files
fiso extract my.iso [path] -o out/     # copy files out
fiso add my.iso notes.txt /notes.txt   # add or replace a file or folder
fiso rm my.iso /old.txt                # remove a file or folder
fiso pack folder/ -o new.iso           # build an ISO from a folder
fiso edit my.iso [path]                # edit a file, a folder or the whole ISO
```

- `add`, `rm` and `edit` change the ISO in place. Use `-o new.iso` to keep the original.
- Paths inside the ISO use forward slashes: `/docs/a.txt`.
- `fiso edit` on a file opens your `$EDITOR` (Notepad, TextEdit or nano by default). Close the editor to save.
- `fiso edit` on a folder opens your file browser. Press Enter in the terminal to save, or `q` to discard. An unfinished edit can be resumed by running the same command again.

## Limitations

- UDF images (such as Windows installer ISOs) are read-only.
- If some entries can't exist on your system (for example links on Windows), fiso refuses to save. Add `-force` to save without them.
- Saving rewrites the whole ISO and needs about twice its size in free disk space.

## License

[MIT](LICENSE)
