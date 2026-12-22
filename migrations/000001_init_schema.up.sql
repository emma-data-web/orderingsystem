CREATE TABLE IF NOT EXISTS books (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    title VARCHAR(100) NOT NULL,
    quantity INT  NOT NULL,
    author VARCHAR(200) NOT NULL,
    price INT NOT NULL

);


CREATE TABLE IF NOT EXISTS book_order (
    order_id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    book_id UUID REFERENCES books(id) ON DELETE CASCADE,
    quantity INT  NOT NULL,
    total_amount INT NOT NULL,
    payment_status VARCHAR(50) DEFAULT 'pending',
    email VARCHAR(255)  NOT NULL,
    first_name VARCHAR(255)  NOT NULL,
    lastname VARCHAR(255)  NOT NULL,
    phone_number VARCHAR(20) NOT NULL,
    buyer_address VARCHAR(255)  NOT NULL,
    created_at TIMESTAMPTZ DEFAULT NOW()

);



