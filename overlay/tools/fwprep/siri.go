// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"os"
	"path/filepath"
)

// siriAssetGlobs are Siri's speech models in the Data volume, with mobileassetd's jobs that
// keep them downloaded and the subscriptions that ask for them.
var siriAssetGlobs = []string{
	"private/var/MobileAsset/AssetsV2/com_apple_MobileAsset_UAF_Siri_*",
	"private/var/MobileAsset/AssetsV2/persisted/AutoAssetDescriptors/AutoAssetDescriptors_Entry_com.apple.MobileAsset.UAF.Siri.*",
	"private/var/MobileAsset/AssetsV2/persisted/AutoSetConfigurations/AutoSetConfigurations_Entry_com.apple.UnifiedAssetFramework_com.apple.siri.*",
	"private/var/db/assetsubscriptiond/UAFAssetSubscriptions.db*",
}

// removeSiriAssets deletes siriAssetGlobs from the root (`fwprep job`, before iOS boots).
func removeSiriAssets(root string) error {
	var errs []error
	for _, g := range siriAssetGlobs {
		all, err := filepath.Glob(filepath.Join(root, g))
		if err != nil {
			return err
		}
		for _, p := range all {
			errs = append(errs, os.RemoveAll(p))
		}
	}
	return errors.Join(errs...)
}
