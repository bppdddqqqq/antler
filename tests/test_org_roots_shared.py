"""install.sh and doctor.sh carry the same org_roots Python on purpose (doctor
has to diagnose a broken installer), so the two copies must not drift. Only
doctor's one extra comment line may differ."""
import os
import unittest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
START = "src, market = sys.argv[1], sys.argv[2]\n"
END = "\n' \"$SRC\" "
DOCTOR_ONLY = "# Local scope lives at the MAIN checkout toplevel -- see install.sh org_roots."


def org_roots(script):
    with open(os.path.join(ROOT, script)) as f:
        text = f.read()
    start = text.index(START)
    body = text[start:text.index(END, start)]
    return [line for line in body.splitlines() if line.strip() != DOCTOR_ONLY]


class OrgRootsIsShared(unittest.TestCase):
    def test_install_and_doctor_carry_the_same_python(self):
        self.assertEqual(org_roots("install.sh"), org_roots("doctor.sh"))

    def test_the_shared_python_reports_a_leftover_plugin(self):
        self.assertIn('print("%s|%s|%s|leftover|" % (k, path, top))', "\n".join(org_roots("install.sh")))

    def test_the_shared_python_enables_project_skills(self):
        self.assertIn('print("%s|%s|%s|%s|" % (pid, path, top, state))', "\n".join(org_roots("install.sh")))


if __name__ == "__main__":
    unittest.main()
