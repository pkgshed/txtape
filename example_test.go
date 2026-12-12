package txtape_test

import (
	"fmt"
	"io/fs"
	"log"

	"github.com/pkgshed/txtape"
)

// ExampleArchive_FS reads a sysfs fixture through its symbolic links.
func ExampleArchive_FS() {
	archive, err := txtape.Parse([]byte(`#!txtape/v1
A block device as sysfs presents it.
-- block/sda, type=symlink
../devices/pci0000:00/0000:00:1f.2/ata1/host1/target1:0:0/1:0:0:0/block/sda
-- devices/pci0000:00/0000:00:1f.2/ata1/host1/target1:0:0/1:0:0:0/block/sda/queue/rotational
1
-- devices/pci0000:00/0000:00:1f.2/ata1/host1/target1:0:0/1:0:0:0/block/sda/size, final-newline=false
3907029168
`))
	if err != nil {
		log.Fatal(err)
	}
	sysfs, err := archive.FS()
	if err != nil {
		log.Fatal(err)
	}

	size, err := fs.ReadFile(sysfs, "block/sda/size")
	if err != nil {
		log.Fatal(err)
	}
	target, err := fs.ReadLink(sysfs, "block/sda")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("size %q\n", size)
	fmt.Println("link", target)
	// Output:
	// size "3907029168"
	// link ../devices/pci0000:00/0000:00:1f.2/ata1/host1/target1:0:0/1:0:0:0/block/sda
}

// ExampleFormat writes golden output with attributes only where they differ from the
// default.
func ExampleFormat() {
	archive := &txtape.Archive{
		Description: "Golden output of the report command.\n",
		Files: []txtape.File{
			{Name: "report.json", Data: []byte(`{"disks":2}`)},
			{Name: "bin/report", Mode: 0o755, Data: []byte("#!/bin/sh\n")},
			{Name: "cache", Type: txtape.TypeDir},
			{Name: "id.bin", Encoding: txtape.EncodingHex, Data: []byte{0xde, 0xad, 0xbe, 0xef}},
		},
	}
	formatted, err := txtape.Format(archive)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(string(formatted))
	// Output:
	// #!txtape/v1
	// Golden output of the report command.
	// -- report.json, final-newline=false
	// {"disks":2}
	// -- bin/report, mode=0755
	// #!/bin/sh
	// -- cache, type=dir
	// -- id.bin, encoding=hex
	// deadbeef
}
