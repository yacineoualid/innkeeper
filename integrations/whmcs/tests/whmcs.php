<?php
// SPDX-License-Identifier: Apache-2.0

/**
 * Calls the module as the documentation of WHMCS for developers says that WHMCS does. None of WHMCS
 * is in here, and nobody of the project has it: this stands in its place for the tests.
 *
 *   echo '{"function": "CreateAccount", "params": {"serviceid": 4711, ...}}' | php whmcs.php
 *
 * prints what the function returned, what WHMCS would have in its log of modules, the properties of
 * the service that were saved, and what was written into the table of the services.
 */

namespace WHMCS\Service {
    class Status
    {
        const ACTIVE = 'Active';
        const SUSPENDED = 'Suspended';
    }
}

namespace WHMCS\Database {
    /** Keeps what would be written into WHMCS's database. */
    class Capsule
    {
        public static $written = array();
        private $table;
        private $where = array();

        public static function table($name)
        {
            $t = new self();
            $t->table = $name;
            return $t;
        }

        public function where($column, $value)
        {
            $this->where[$column] = $value;
            return $this;
        }

        public function update(array $values)
        {
            self::$written[] = array('table' => $this->table, 'where' => $this->where, 'values' => $values);
            return 1;
        }
    }
}

namespace {
    error_reporting(E_ALL);
    // A notice would be in the middle of a page of WHMCS.
    set_error_handler(function ($level, $text, $file, $line) {
        fwrite(STDERR, "$text in $file:$line\n");
        exit(3);
    });

    define('WHMCS', true);

    class Kept
    {
        public $saved = array();

        public function save(array $properties)
        {
            $this->saved = $properties + $this->saved;
        }
    }

    $log = array();

    /** The documentation says that the last argument is replaced by stars in all that is kept. */
    function logModuleCall($module, $action, $request, $response, $processed = '', $masked = array())
    {
        global $log;
        $line = array('module' => $module, 'action' => $action);
        foreach (array('request' => $request, 'response' => $response, 'processed' => $processed) as $k => $v) {
            $v = is_string($v) ? $v : print_r($v, true);
            // What was not masked in time is what a reader of the log would have seen.
            $line['unmasked'] = ($line['unmasked'] ?? false) || $v !== str_replace($masked, '', $v);
            $line[$k] = str_replace($masked, '***', $v);
        }
        $log[] = $line;
    }

    $asked = json_decode(stream_get_contents(STDIN), true);
    $params = $asked['params'] ?? array();
    $kept = new Kept();
    $params['model'] = (object) array('serviceProperties' => $kept);

    ob_start();
    require __DIR__ . '/../modules/servers/innkeeper/innkeeper.php';
    $function = 'innkeeper_' . $asked['function'];
    if (!function_exists($function)) {
        fwrite(STDERR, "the module has no $function\n");
        exit(4);
    }
    $result = in_array($asked['function'], array('MetaData', 'ConfigOptions'), true) ? $function() : $function($params);
    $printed = ob_get_clean();

    echo json_encode(array(
        'result' => $result,
        'log' => $log,
        'saved' => (object) $kept->saved,
        'written' => WHMCS\Database\Capsule::$written,
        'printed' => $printed,
        'php' => PHP_VERSION,
    ), JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR), "\n";
}
