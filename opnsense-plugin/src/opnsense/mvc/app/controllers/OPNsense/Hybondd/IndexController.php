<?php

/*
 * Copyright (C) 2026 Telekom5GHybrid contributors
 * All rights reserved.
 */

namespace OPNsense\Hybondd;

class IndexController extends \OPNsense\Base\IndexController
{
    public function indexAction()
    {
        $this->view->general = $this->getForm('general');
        $this->view->pick('OPNsense/Hybondd/index');
    }
}
