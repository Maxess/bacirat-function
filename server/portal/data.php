<?php
declare(strict_types=1);

// Only these columns cross the school boundary. Credentials are mapped separately.
const SCHOOL_FIELDS = [
    'academic_years'=>'year_name status is_default',
    'settings'=>'key_name key_value',
    'classes'=>'id name academic_year',
    'class_schedules'=>'id academic_year class_name day_of_week period_num subject_name teacher_id',
    'students'=>'id first_name last_name class_name academic_year status',
    'teachers'=>'id full_name last_name status is_deputy',
    'admins'=>'id name role permissions status',
];
const ROLES = ['student'=>'دانش‌آموز','teacher'=>'دبیر','admin'=>'مدیر'];
const LOCAL_STORE = 'mtg_plug_store_00000000000000000000000000000001';

function fields(string $table): array
{
    $names = explode(' ', SCHOOL_FIELDS[$table]);
    if (isset(ROLES[substr($table,0,-1)])) array_push($names,'login_name','login_hash');
    return $names;
}

function baciDigits(string $value): string
{
    return strtr($value,array_combine(preg_split('//u','۰۱۲۳۴۵۶۷۸۹٠١٢٣٤٥٦٧٨٩',-1,PREG_SPLIT_NO_EMPTY),str_split('01234567890123456789')));
}

function baciSerialProof(string $key, int $id, string $serial): ?string
{
    $digits=ltrim(preg_replace('/[^0-9]/','',baciDigits($serial)), '0');
    if (strlen($digits)<4 || strlen($key)!==64) return null;
    return hash_hmac('sha256',"portal-serial-v1:$id:$digits",$key);
}

function exportSchool(PDO $db, array $mapping, array $bells): array
{
    $data = ['bells'=>$bells];
    $db->beginTransaction();
    try {
        foreach (SCHOOL_FIELDS as $table=>$list) {
            $select = [];
            foreach (fields($table) as $field) {
                // These fields are added by includes/school_roles.php after the base SQL install.
                if ($table==='teachers' && in_array($field,['last_name','is_deputy'],true)) {
                    try { $db->query("SELECT `$field` FROM teachers LIMIT 0"); }
                    catch (PDOException $e) {
                        if (!in_array($e->getCode(),['42S22','HY000'],true)) throw $e;
                        $select[] = $field==='last_name' ? "'' AS last_name" : '0 AS is_deputy';
                        continue;
                    }
                }
                $source = $mapping[$table][$field] ?? $field;
                if (!preg_match('/^[a-zA-Z_][a-zA-Z_0-9]*$/D',$source)) throw new InvalidArgumentException();
                $select[] = "`$source` AS `$field`";
            }
            if ($table==='students' && isset($mapping[$table]['serial_number'])) $select[]='`serial_number`';
            $where = $table === 'settings' ? " WHERE key_name IN ('school_name','current_academic_year')" : '';
            $data[$table] = $db->query('SELECT '.implode(',',$select)." FROM `$table`".$where)->fetchAll(PDO::FETCH_ASSOC);
        }
        return $data;
    } finally { $db->rollBack(); }
}

function installPortal(PDO $db): void
{
    foreach (SCHOOL_FIELDS as $table=>$list) {
        $columns = [];
        foreach (fields($table) as $field) {
            $type = match($field) {
                'id'=>'BIGINT PRIMARY KEY', 'teacher_id'=>'BIGINT',
                'login_name'=>'VARCHAR(190) UNIQUE', default=>'TEXT',
            };
            $columns[] = "`$field` $type";
        }
        if ($table==='class_schedules') $columns[]='INDEX (teacher_id)';
        $db->exec("CREATE TABLE IF NOT EXISTS `$table` (".implode(',',$columns).') ENGINE=InnoDB DEFAULT CHARSET=utf8mb4');
    }
    $db->exec('CREATE TABLE IF NOT EXISTS '.LOCAL_STORE.' (bucket VARCHAR(191),item VARCHAR(255),payload LONGTEXT NOT NULL,PRIMARY KEY(bucket,item)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin');
}

function importSchool(ClassroomStore $store, array $data, ?int $admin, ?callable $afterImport=null): void
{
    $db = $store->db;
    $store->tx(static function () use ($db,$store,$data,$admin,$afterImport) {
        if (!is_array($data['bells'] ?? null) || !$data['classes'] || !$data['admins']) throw new UnexpectedValueException();
        foreach (SCHOOL_FIELDS as $table=>$list) {
            if (!is_array($data[$table] ?? null)) throw new UnexpectedValueException();
            $db->exec("DELETE FROM `$table`");
            $fields = fields($table);
            $stmt = $db->prepare("INSERT INTO `$table` (`".implode('`,`',$fields).'`) VALUES ('.implode(',',array_fill(0,count($fields),'?')).')');
            foreach ($data[$table] as $row) {
                if (array_diff($fields,array_keys($row))) throw new UnexpectedValueException();
                if (array_key_exists('login_hash',$row) && (!trim((string)$row['login_name']) || !password_get_info((string)$row['login_hash'])['algo'])) {
                    throw new UnexpectedValueException('Unsupported login fields');
                }
                $stmt->execute(array_map(fn($key)=>$row[$key],$fields));
            }
        }
        $store->delete('student-serial');
        foreach ($data['students'] as $student) {
            if (!empty($student['serial_proofs'])) {
                $store->put('student-serial',(string)$student['id'],$student['serial_proofs']);
            }
        }
        foreach ($data['books'] ?? [] as $bucket=>$items) {
            if (!in_array($bucket,['textbook-map','textbook-grades'],true) && !str_starts_with($bucket,'textbook:')) throw new UnexpectedValueException();
            $store->delete($bucket);
            foreach ($items as $id=>$item) $store->put($bucket,(string)$id,$item);
        }
        if (isset($data['subjects'])) $store->put('portal','subjects',$data['subjects']);
        $year = cl_current_year($db);
        $root = $admin ?? (int)$db->query("SELECT id FROM admins WHERE role='super_admin' AND status=1")->fetchColumn();
        if (!$root || !cl_is_super_admin($db,cl_school_account($db,'admin',$root,$year))) throw new UnexpectedValueException();
        if ($afterImport) $afterImport();
        $store->put('portal','snapshot',['bells'=>$data['bells'],'time'=>time(),'version'=>bin2hex(random_bytes(16))]);
    });
}
