# Boots Android at the reader's exact resolution.
# screenrecord drops the last row of an odd-height display.
height=$(( HEIGHT + HEIGHT % 2 ))
exec /init androidboot.hardware=redroid ro.setupwizard.mode=DISABLED \
  androidboot.redroid_width="$WIDTH" \
  androidboot.redroid_height="$height" \
  androidboot.redroid_dpi="$DPI" \
  androidboot.redroid_gpu_mode=guest \
  androidboot.use_memfd=1
