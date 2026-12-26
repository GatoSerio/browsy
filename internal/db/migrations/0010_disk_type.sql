-- What each entry under the disks root is (usb, drive, folder, network), as
-- last seen while mounted, so an unplugged disk keeps its icon.
ALTER TABLE disks ADD COLUMN type TEXT;
