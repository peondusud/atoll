# A first try on real disks

A try of Atoll on two NTFS disks of a Windows PC, which it starts on Debian 13 from a USB stick. Nothing is installed on the PC, no disk is formatted, and Windows starts again as before once the stick is out. It takes about an hour, copies included.

The commands of parts 5 to 7 were played on 28 December 2026 on two NTFS images mounted with ntfs-3g in a Debian 13 container, the daemon started by hand. The start from the stick, and the same on ntfs3 with real disks, are yet to be tried.

## What it touches

- On each of the two disks, the folder `media/`, which you make, and `Atoll/`, which Atoll makes beside it: its marker, its trash and its working copies. Every other folder of the disk stays as it is.
- The stick, which is erased when the image is written to it.
- Nothing else: the configuration and the catalog live in the memory of the Debian session, and are gone when it ends.

Take two disks that hold nothing you would miss: old ones, or two USB sticks of 16 GB or more, formatted in NTFS. **Unplug every other disk first**, the USB ones before you write the stick, the internal ones, their data cable out, before you start from it: a disk that is not there cannot be chosen by mistake. Linux's NTFS drivers have seen less use than Windows' own, and a first try is no place for the only copy of anything. Two partitions of one disk do not do: Atoll refuses them.

## 1. In Windows

1. On each of the two disks, make a folder `media`, at the top. In the first one's, put a few **copies** of films, in folders as a media library has them, `media\Movies\Film A (2020)\Film A (2020).mkv`. Leave the second one's empty.
2. Check that neither disk is encrypted: `manage-bde -status` in an administrator's PowerShell says `Protection Off` for both. Keep the BitLocker recovery key of the system disk at hand if it has one: some PCs ask for it after a start from USB.
3. Download `debian-live-13.x.y-amd64-gnome.iso` and `SHA256SUMS` from <https://cdimage.debian.org/debian-cd/current-live/amd64/iso-hybrid/>, compare the hash (`Get-FileHash`), and write the image to a stick of 8 GB or more with [Rufus](https://rufus.ie/), in DD mode. Check twice which disk Rufus is to erase: with every other USB disk unplugged, the stick is the only one it lists.
4. Shut Windows down with `shutdown /s /t 0`, not from the menu. Fast Startup leaves a disk half in use, and Atoll then only reads it.

## 2. Starting Debian

Start the PC from the stick, through the firmware's boot menu (F8, F11 or F12 on most boards), and choose **Live system**. Never **Install**, which writes to the PC's disks. The session's account is `user`, its password `live`.

Set the keyboard and the network in the settings, then open a terminal.

## 3. Finding the two disks

```bash
lsblk -o NAME,SIZE,FSTYPE,LABEL,UUID,TRAN,MODEL
```

Note the `UUID` of the two NTFS partitions, 16 characters each. The names `sda`, `sdb` change from one start to the next, the UUID does not. Look at each first, read only:

```bash
sudo mkdir -p /mnt/d1 /mnt/d2
sudo mount -t ntfs3 -o ro,iocharset=utf8 UUID=<first> /mnt/d1
ls /mnt/d1 /mnt/d1/media
sudo umount /mnt/d1
```

The same for the second, on `/mnt/d2`. A disk that is not the one you meant stops here, with nothing written.

## 4. Mounting them

Add these two lines to `/etc/fstab` (`sudo nano /etc/fstab`):

```
UUID=<first>  /mnt/d1 ntfs3 iocharset=utf8,windows_names,nofail,x-systemd.device-timeout=10s 0 0
UUID=<second> /mnt/d2 ntfs3 iocharset=utf8,windows_names,nofail,x-systemd.device-timeout=10s 0 0
```

```bash
sudo chattr +i /mnt/d1 /mnt/d2
sudo systemctl daemon-reload
sudo mount /mnt/d1 && sudo mount /mnt/d2
```

If a mount is refused, or is read only, Windows did not close the volume: start Windows again, shut it down as above, and never force the mount.

## 5. Installing Atoll and making the pool

Download the `.deb` of the [latest release](https://github.com/peondusud/atoll/releases), check it as the README says, then:

```bash
sudo apt update && sudo apt install ./atoll_<version>-1_amd64.deb
sudo atoll init --pool-id try --view-mount /mnt/pool
```

Add this to `/etc/atoll/atoll.toml`, so that a copy starts after a minute rather than ten, and so that a film deleted through the merged view goes to the trash:

```toml
[defaults]
replicas = 1
settle = "1m"

[trash]
link_guard = true
```

Without `link_guard`, mergerfs deletes every copy of a film at once, as it is asked to, and nothing is left to put back.

```bash
sudo atoll rules check
sudo atoll disk add /mnt/d1 --id d1 --dry-run
sudo atoll disk add /mnt/d1 --id d1
sudo atoll disk add /mnt/d2 --id d2
sudo systemctl enable --now atoll
sudo atoll status
```

`status` must say both disks `online`. If it says `readonly`, it gives the reason.

## 6. The merged view

```bash
sudo mkdir -p /mnt/pool
sudo atoll mergerfs-config | sudo tee -a /etc/fstab
sudo systemctl daemon-reload && sudo mount /mnt/pool
ls /mnt/pool
```

## 7. What to try

| Do | Then |
|---|---|
| Wait a few minutes | each film is on both disks: `sudo atoll status` says `ok` for all, and `cmp` finds the two copies alike |
| Copy a new film into `/mnt/pool/Movies/` | it reaches the second disk by itself |
| Rename its folder in `/mnt/pool` | both disks follow |
| Delete it in `/mnt/pool` | `sudo atoll trash list` holds both copies after a few minutes, and `sudo atoll trash restore "<path>" --yes` puts one back, of which Atoll makes the second again |
| `sudo systemctl stop atoll` | every film is still there, on each disk and in `/mnt/pool` |
| Leave the disks alone for an hour | `sudo smartctl -n standby -i /dev/sdX` says `STANDBY` for a disk that sleeps, and does not wake it |

A USB disk unplugged while it copies is a good try too, but one for later, once these pass.

## 8. Leaving

```bash
sudo atoll status --json > ~/status.json
sudo journalctl -u atoll -o cat > ~/atoll.log
sudo systemctl stop atoll
sudo umount /mnt/pool /mnt/d1 /mnt/d2
sudo poweroff
```

Copy `status.json` and `atoll.log` somewhere before the last command: they go with the session. They hold the names of the films, so read them before you share them.

Back in Windows, the films are in `media\` on both disks, and open as any file. `Atoll\` can be deleted if you do not go on.
