<?php

/*
 * Copyright (C) 2026 Telekom5GHybrid contributors
 * All rights reserved.
 */

namespace OPNsense\Hybondd\Api;

use OPNsense\Base\ApiMutableModelControllerBase;

class SettingsController extends ApiMutableModelControllerBase
{
    protected static $internalModelClass = '\OPNsense\Hybondd\Hybondd';
    protected static $internalModelName = 'hybondd';
}
