"""Generate a short-lived demo issuer in memory. Persist only its public certificate."""
import datetime as dt
import ipaddress
from pathlib import Path
import sys
from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import rsa

folder = Path(sys.argv[1])
address = ipaddress.ip_address(sys.argv[2])
leaf = folder / "gateway/server.crt"
pem = serialization.Encoding.PEM
now = dt.datetime.now(dt.timezone.utc)
if leaf.exists() and (folder / "gateway/server.key").exists() and (folder / "Hydra-CA.crt").exists():
    old = x509.load_pem_x509_certificate(leaf.read_bytes())
    names = old.extensions.get_extension_for_class(x509.SubjectAlternativeName).value
    if address in names.get_values_for_type(x509.IPAddress) and old.not_valid_after_utc > now + dt.timedelta(days=1):
        sys.exit(0)

issuer = x509.Name([x509.NameAttribute(x509.NameOID.COMMON_NAME, f"Hydra demo {address}")])
root = rsa.generate_private_key(public_exponent=65537, key_size=3072)
key = rsa.generate_private_key(public_exponent=65537, key_size=2048)

def certificate(subject, public, ca):
    return (x509.CertificateBuilder().subject_name(subject).issuer_name(issuer)
            .public_key(public).serial_number(x509.random_serial_number())
            .not_valid_before(now - dt.timedelta(minutes=5))
            .not_valid_after(now + dt.timedelta(days=30))
            .add_extension(x509.BasicConstraints(ca, 0 if ca else None), True)
            .add_extension(x509.KeyUsage(True, False, not ca, False, False, ca, ca, False, False), True)
            .add_extension(x509.ExtendedKeyUsage([x509.ExtendedKeyUsageOID.SERVER_AUTH]), False))

ca = (certificate(issuer, root.public_key(), True)
      .add_extension(x509.NameConstraints([x509.IPAddress(ipaddress.ip_network(f"{address}/32"))],
                                         [x509.DNSName(".")]), True)
      .sign(root, hashes.SHA256()))
subject = x509.Name([x509.NameAttribute(x509.NameOID.COMMON_NAME, str(address))])
server = (certificate(subject, key.public_key(), False)
          .add_extension(x509.SubjectAlternativeName([x509.IPAddress(address)]), False)
          .sign(root, hashes.SHA256()))
(folder / "Hydra-CA.crt").write_bytes(ca.public_bytes(serialization.Encoding.DER))
(folder / "ca.pem").write_bytes(ca.public_bytes(pem))
(folder / "gateway/server.key").write_bytes(key.private_bytes(
    pem, serialization.PrivateFormat.PKCS8, serialization.NoEncryption()))
leaf.write_bytes(server.public_bytes(pem))
